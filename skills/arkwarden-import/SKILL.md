---
name: arkwarden-import
description: Bring existing AWS, Azure or Google Cloud resources under Terraform or OpenTofu with ArkWarden Import, audit what no state manages, and check or accept drift. Use when the user wants to import, adopt or codify infrastructure that already exists, find unmanaged resources, or see what changed in the cloud since the roots were applied.
---

# ArkWarden Import

ArkWarden Import lists cloud resources, imports the ones a selection file includes, and writes Terraform roots that plan with no changes. It only reads the cloud and writes files: it never changes your cloud or your state. To check its work it applies an import-only plan to a private state file, which it removes. Your job is to run it with the user, never past them.

## Rules

- Never run `terraform apply`, `tofu apply`, `terraform import` or any command that changes state or the cloud. Applying is the user's step.
- Never write a secret value into a file, a prompt or a command. Generated roots take secrets as `sensitive` variables without defaults; the user sets them from their secret store or with `TF_VAR_<name>`.
- Never start an import, a drift run, a drift accept or a verify run the user hasn't agreed to. Show what it will read or change first.
- Use the ArkWarden Import MCP tools when they are available (`discover`, `import`, `report`, `drift`, `drift_accept`, `verify`): `import`, `drift`, `drift_accept` and `verify` ask the user to confirm themselves. Otherwise use the CLI, and ask the user before each of those commands.
- Never edit `selection.yaml` or a drift decisions file after the user has confirmed a run on it: the MCP server then refuses the run.
- After any edit to a generated root, call `verify` (or `arkwarden-import verify`) on it. If it isn't clean, revert the edit and say what it changed; never apply an edit that doesn't verify.
- After editing a shared module, verify every root that calls it, not only the root you edited. `verify` can't catch a resource removed together with its import block (there is no state to compare with), so never delete resources to make a plan clean.
- Don't pass `--force-unlock`, `--include-owned` or `--allow-partial` unless the user asks for them.

## Workflow

### 1. Discover

Ask which provider, which accounts, subscriptions or projects, which regions and which services. `arkwarden-import services <provider>` lists the services; `--services='*'` takes them all.

```sh
arkwarden-import discover aws --profile prod --services=vpc,subnet,sg,s3 --regions=eu-west-2 --pick=false
arkwarden-import discover azure --services=resource_graph --resource-group=web --pick=false
arkwarden-import discover google --services='*' --projects=my-project --regions=global,europe-west2 --pick=false
```

`--pick=false` skips the terminal picker. If part of the estate is already under Terraform, add `--managed-state` with that state (state files, a directory, `s3://`, `gs://`, an Azure blob URL, `tfc://<organization>/<workspace>`, or `backend`), so nothing is imported twice.

For a resource type no service lists, ArkWarden Import can list it through Terraform's own list resources: `--services=query --query-types=aws_flow_log` (the `query_types` parameter over MCP), with Terraform 1.14 or later, not OpenTofu. `discover` and `--check` say how many list calls that makes. Their tags are read on AWS and Azure only, where the Tagging API or Resource Graph knows the resource; where tags aren't read, tag rules and `--env-tags` can't decide them.

### 2. Review the selection with the user

`selection.yaml` lists each resource with `include: true` or `false`, and the reason for each exclusion. The default selection leaves out what the cloud creates itself and what another tool manages (CloudFormation, a `ManagedBy` tag, another state). Summarise it for the user by type and scope, point out the exclusions and anything marked `new: true`, and change only what they ask for. They can review it themselves with `arkwarden-import pick --selection selection.yaml`.

### 3. Import (the user confirms)

Run the provider command with the same flags as `discover` and the selection file:

```sh
arkwarden-import aws --profile prod --services=vpc,subnet,sg,s3 --regions=eu-west-2 --selection=selection.yaml
```

Over MCP, the `import` tool asks the user to confirm; a client that can't ask returns the command for the user to run. Over the CLI, show the command and wait for the user's go-ahead. Later runs:

- new resources: `discover` again, review what is `new`, then the provider command with `--selection=selection.yaml --incremental`, with `--managed-state` once `imports.tf` is deleted;
- a run that failed part way: the same command with `--resume`;
- generate the roots again: `--regenerate`.

### 4. Verify and read the report

Each root goes through the verification gate (eight checks: format, validate, a plan with no changes, the output standard, scanners, secrets, determinism and moved blocks). Read `infrastructure/_reports/report.md` (or the `report` tool, or `arkwarden-import report`) and tell the user what was imported, what was left out and why, and which secret variables each root needs. After any edit to a root, check it again before `imports.tf` is deleted: the `verify` tool (it asks the user to confirm, and returns `clean`), or `arkwarden-import verify [output-directory]`, with `roots` or `--root` to check only the roots you edited.

- `clean: true`: every check passed and the plan imports the resources and changes nothing else. The edit is accepted.
- `clean: false`: revert the edit now. Each failing root lists its failed checks and, for a plan, its `changes`: the first resources the plan would update, replace or delete besides the imports, with the arguments an update changes, which tells what the edit did. Fix the edit and verify again, or leave the code as it was; never apply it. A root that couldn't be checked (exit code 2) proves nothing either way: report why.
- `verify` runs Terraform on a private copy of each root with the server's credentials, so it refuses roots that use providers or modules ArkWarden Import doesn't generate; tell the user to run `arkwarden-import verify` on such roots themselves.
- Secret variables need values from a git-ignored `secrets.auto.tfvars` file in the root, as the tool doesn't read `TF_VAR_` variables; never write a secret value into one yourself.

### 5. Apply: the user's step

Tell the user how, and stop there:

```sh
cd infrastructure/aws/<account>/eu-west-2
terraform init
terraform plan    # imports every resource, changes nothing
terraform apply   # records the resources in the state, without changing them
rm imports.tf
```

Resources in `rejected.hcl` weren't imported; Terraform doesn't load that file.

## Audit

To show what no Terraform state or other tool manages, without importing anything, run `discover` with `--managed-state` pointing at the existing state, and summarise the selection file: what is included is unmanaged, and each exclusion says what manages it. Stop there unless the user wants to import.

## Drift

After the roots are applied, drift shows what changed in the cloud and which changes the next apply would undo. It changes neither the state nor the cloud, but it runs the roots' providers with the user's credentials: run it only on roots the user trusts.

1. Report first: the `drift` tool, or `arkwarden-import drift [output-directory] --detailed-exitcode`. Show the user the changes.
2. Accept only what the user chooses, with rules (the last rule that matches decides):

```sh
arkwarden-import drift infrastructure --accept 'attribute=tags.*' --keep 'type=aws_security_group'
```

Over MCP, `drift_accept` takes the same rules in `rules` (`accept attribute=tags.*`, `keep type=aws_security_group`) or a `decisions` file, and asks the user to confirm. `--write-decisions` (or `write_decisions`) writes the changes into a decisions file for the user to decide change by change. Accepted changes are edited into the code; the user reviews and applies them.

## Exit codes

| Code | Import | Drift with `--detailed-exitcode` | Verify |
|---|---|---|---|
| 0 | Everything was imported | No drift left to revert | Every check passed |
| 1 | Something couldn't be imported | | A check failed |
| 2 | The run couldn't start (credentials, Terraform, state) | A root couldn't be checked | A root couldn't be checked |
| 3 | Partial, with `--allow-partial` | | |
| 4 | | Drift is left that the next apply reverts | |
| 5 | | An accepted change failed verification and wasn't written | |
| 6 | `--policy-fail-on` or `--policy-fail-on-unjudged`: policy findings on, or unread tags of, selected resources; nothing was generated | | |
| 130, 143 | Interrupted or terminated | Interrupted or terminated | Interrupted or terminated |

`verify` exits 0 when every check passed, 1 when one failed and 2 when a root couldn't be checked. Drift and verify exit 0, saying there is nothing to check, for an output directory with no roots.

On 1 or 3, read `infrastructure/_reports/report.json` (`failures`, `directories[].left_out`, `directories[].checks`); on 2, the last line of the log.

## More

- Commands and flags: <https://arkwarden-io.github.io/arkwarden-import/usage/>
- MCP tools: <https://arkwarden-io.github.io/arkwarden-import/mcp/>
- Drift: <https://arkwarden-io.github.io/arkwarden-import/drift/>
- Troubleshooting: <https://arkwarden-io.github.io/arkwarden-import/troubleshooting/>
