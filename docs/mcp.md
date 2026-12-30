# AI agents (MCP)

`arkwarden-import mcp` serves ArkWarden Import to AI agents such as Claude Code, Copilot or Cursor over the [Model Context Protocol](https://modelcontextprotocol.io), on stdin and stdout. Its tools run the same binary, so they behave like the command line:

| Tool | What it does |
|---|---|
| `discover` | Lists a provider's resources into a selection file, and summarises what it includes and excludes, with the reasons for the first 50 exclusions and a count of the rest, which the selection file has. With `app`, which is `--app` once for each seed (a resource's import ID or ARN, or `tag:<key>=<value>`), it includes the seeds and what they refer to, as far as the listing says, with no request to the cloud, and leaves the rest out with a reason that names the application; `app_dependents` is `--app-dependents`, which includes what refers to the seeds too. A seed that names no listed resource fails the run before a file is written. With `profile`, whether the parameter or the configuration file sets it, it asks the user to confirm first, as the listing is read with another identity of theirs and shown to the agent; it does so too when the scope, from the parameters or the configuration file, names `accounts`, an `organization`, `folders` or a `management_group`, or subscriptions or projects other than the environment's own (ARM_SUBSCRIPTION_ID, GOOGLE_CLOUD_PROJECT), including a single one where the environment names none, and asks nothing for the credentials' own default scope |
| `import` | Generates configuration from a selection file. It asks the user to confirm first, through MCP elicitation. With `with_dependencies`, which is `--with-dependencies`, it also imports the resources the selection leaves out that the ones it keeps refer to, as far as the listing says, instead of reading them through data sources, with no request to the cloud, and the confirmation says so. With `incremental`, which runs Terraform's init and validate on the roots `out` already has, it checks those roots as `drift` does (see below) before it asks, and again on the user's answer. It does the same with `regenerate`, and for any import into an `out` that already holds configuration. With `remove_gone` too, which only `incremental` takes and which the command refuses without it, the import also removes from those roots the resources they have that it found no longer in the cloud, where it listed every resource of their type, and the confirmation says so: it deletes their resource and import blocks and writes a removed block with `destroy = false` for each into `moves.tf`, so a plan makes state forget them without destroying anything. If a policy judged the selection file (`discover --policy` or `policy`), the confirmation also says what the file records of the findings, as recorded in the file and not verified (the file can be edited, so it never says the policies found nothing), and whether entries were edited since. The tool takes no policy directories, so it doesn't judge again or stop on findings; the command line's `--policy` judges the selection afresh before it reads anything, and `--policy-fail-on` stops on the findings (see [Policy before import](usage.md#policy-before-import)). A client that can't ask gets the command to run instead |
| `report` | Returns an import's report, or with `kind` set to `drift` the drift report, `drift.md` (without `kind`, the drift report when the output directory has no import report): its first 256 KiB, cut after a whole line, and then how much is left out and where the full report is |
| `drift` | Checks the roots in an output directory for what changed in the cloud since they were applied, as [`arkwarden-import drift`](drift.md) does, and returns the totals, the first 200 changes, the roots that couldn't be checked and the exit code. It changes neither the code nor the state, but runs Terraform's init and plan on the roots, which run their providers with the server's credentials: it refuses roots that use other providers than ArkWarden Import generates roots with (see below), and asks the user to confirm first, through MCP elicitation, naming each parameter the run sets, such as `force_unlock`, `catalogue`, `engine_timeout`, `engine_parallelism` and `parallel`. A client that can't ask gets the command to run instead |
| `drift_accept` | Takes the cloud's values of the changes that `rules` or a `decisions` file accept into the roots' code. It refuses the roots `drift` refuses, and asks the user to confirm first, through MCP elicitation, before Terraform runs, with the rules or the decisions file and the parameters the run sets, as for `drift`. With `write_decisions`, it writes the run's changes into the decisions file. A client that can't ask gets the command to run instead |
| `verify` | Checks the roots in an output directory again after an edit to their code, as [`arkwarden-import verify`](usage.md) does, with the verification gate (format, validate, a plan that shows nothing but the imports, the output standard, scanners, secrets and determinism), and returns whether every root's plan is still clean, for each root which checks passed, and for a plan with other changes the first 50 of them with what the plan does to each. It changes neither the code nor the state, but runs Terraform's init and plan on a private copy of each root, which run their providers with the server's credentials: it refuses the roots `drift` refuses (see below), and asks the user to confirm first, through MCP elicitation, naming each parameter the run sets. A client that can't ask gets the command to run instead |

Their parameters are named after the flags they set: `provider`, `services`, `query_types`, `owner_keys`, `selection` and `config`, for `discover` also `app` and `app_dependents`, and for `import` also `out`, `engine`, `incremental`, `remove_gone`, `with_dependencies` and `regenerate`; `report` takes `out` and `kind` (`import` or `drift`); `verify` takes the parameters of `drift` that its command has as flags, described below. `owner_keys`, for `discover` and `import`, are the tag or label keys, tried in order, whose value says who owns a resource, for the report's owner and the selection file's owner rules (default: `owner`, `Owner`, `team` and `Team`); they are read from the tags the listing returned, so they cost no request.

`config` is a [configuration file](configuration.md), passed on as `--config`: it has to be under `--root`, as the other files do, and sets what the other parameters don't, as on the command line, where a parameter wins over the file. Each tool takes only the settings that its command applies from the file and that its parameters set.

`discover` and `import` take `engine`, `owner-keys`, `query-types` and `services`, and for aws `accounts`, `cfn-ignore`, `cfn-stack`, `policy-style`, `profile` and `regions`, for azure `azapi`, `management-group`, `resource-group` and `subscriptions`, for google `folders`, `organization`, `projects` and `regions`, each under `settings` or that provider's section, with `backend` and `environments`. `drift` and `drift_accept` take `engine` and `engine-timeout` under `settings` alone, as drift applies nothing else of the file.

A file that sets anything else is refused before anything runs, `drift`'s check too: `terraform-path`, which names a binary to run, settings that name files or directories, such as `catalogue` (`drift` takes it as a parameter, checked under `--root`), `managed-state`, `policy` or `selection`, `modules`, the modes `incremental`, `regenerate`, `remove-gone` and `force-unlock`, which only the tools' parameters set, as the confirmation describes the run from them, a setting of one provider's for another, and every other flag the tools don't set; run the command line for those.

Each tool opens the file once, refuses it if it isn't the file its path leads to under `--root` once open or if it has another name, a hard link, and runs from a private copy of what it read; selection and decisions files, and the report `report` returns, are read the same way, and a path through a junction is refused, as one through a symbolic link that leads out of `--root` is.

`import` checks it with the rest before the user is asked, and the confirmation lists all of it that applies to the run, every field of its settings, of the provider's section, backend and environments, with each value quoted, and says what the import reads with the scope the file sets where the parameters don't, as the command applies it; the confirmation is for that content, as for the selection file: if the agent changes the file before the run, nothing runs.

Where to list is in the provider's own terms, as its command's flags are (see [AWS](aws.md), [Azure](azure.md) and [Google Cloud](google.md)):

| Provider | Parameters | Flags they set |
|---|---|---|
| `aws` | `regions`, `profile`, `accounts`, `cfn_stacks`, `cfn_ignore`, `policy_style` | `--regions`, `--profile`, `--accounts`, `--cfn-stack` and `--cfn-ignore`, once per value, and `--policy-style` |
| `azure` | `subscriptions`, `management_group`, `resource_groups`, `azapi` | `--subscriptions`, `--management-group`, `--resource-group`, `--azapi` |
| `google` | `projects`, `organization`, `folders`, `regions` | `--projects`, `--organization`, `--folders`, `--regions` |

The tools reject a parameter for another provider than the table gives it, such as `regions` for Azure or `organization` for AWS, with an error naming it. The command checks the rest as it checks its flags, and the tool returns its error: a Google scope without `projects`, `organization` or `folders`, an `engine` other than `terraform` or `tofu`, `incremental` with `regenerate`, or `remove_gone` without `incremental`. `import` runs those checks, as `--check` does, before the user is asked to confirm, so a run the command would refuse is never put to them.

The tools themselves also reject a `provider` this ArkWarden Import doesn't have. They also reject, whether the parameters or the configuration file set it:

- services and regions not named like one (letters, digits and `_*.-`);
- query types not named like a resource type (lower-case letters, digits and `_`);
- `query_types` with the `tofu` engine, as OpenTofu has no `terraform query` (in `discover` too, which runs the command without checking first);
- an empty value in a list;
- a comma in a value of a list the flag takes comma-separated, such as `environments`;
- any value or path with a control character such as a newline, which could make the confirmation say something else.

The confirmation quotes the paths, and the command a client that can't ask is given quotes each argument for a POSIX shell.

The user confirms an import seeing what it reads in these terms: the accounts and profile, the subscriptions and resource group, or the projects, organizations and folders, with the regions and services, and the types `query_types` lists through Terraform's list resources (see [Listing through Terraform](usage.md#listing-through-terraform)). With `cfn_stacks`, which imports the resources of those CloudFormation stacks alone (see [Migrating a CloudFormation stack](aws.md#migrating-a-cloudformation-stack)), `services` may be left out: the stacks' resource types say which to list.

Unlike the command line, where `--cfn-stack` needs neither `--all` nor a selection file, `import` still takes the `selection` file `discover` wrote with the same `cfn_stacks`, for the user to confirm what it imports.

`drift` takes these parameters:

| Parameter | What it is |
|---|---|
| `out` | The output directory. |
| `config` | A configuration file under `--root`, read and checked as for the other tools. Its `engine` and `engine-timeout` under `settings` apply where the parameters don't set them. The import's own file, with its scope, backend or environments, is refused. The confirmation lists what it sets, and covers its content. |
| `engine` | The engine. |
| `roots` | Patterns, as `--root` takes them. |
| `parallel` | How many roots at once. |
| `environments` | `all` for every one, which roots of more than one environment need without naming theirs, as for `--environment`. |
| `catalogue` | The directory of catalogue files the import used, under `--root`. |
| `engine_timeout` | A duration such as `30m`, as `--engine-timeout` takes it. |
| `engine_parallelism` | As `--engine-parallelism` takes it. |
| `force_unlock` | As `--force-unlock`. |

`drift_accept` takes those too, and `rules`, `decisions` and `write_decisions`.

`rules` is one ordered list of accept and keep rules, each as a line of drift's [`--rules`](drift.md#accepting-changes) file takes it: `accept` or `keep`, then `all`, or `attribute=`, `type=`, `address=` or `root=` with a pattern, such as `accept attribute=tags.*` or `keep type=aws_security_group`; a rule alone is accepted. They are passed on as `--accept` and `--keep` in their order, so the last rule that matches a change decides, as on the command line and in the GitHub Action's `drift-accept`.

This replaces the separate `accept` and `keep` lists of earlier versions, which put every keep rule after every accept rule. Both tools run drift with `--format json --detailed-exitcode`, so the exit code says whether drift is left (see [Exit codes](drift.md#exit-codes)).

Both tools ask the user before Terraform runs at all, as a run executes the roots' providers: `drift` with the roots, the environments and the configuration file it checks, and `drift_accept` with those and the rules or the decisions file that decide what is written into the code. Call `drift` first, and show the user its changes, for them to know what the rules would accept: `drift_accept` doesn't check before asking.

`keep` rules or `write_decisions` alone write no code, and the confirmation says so; they still run Terraform, so the user is asked all the same. The confirmation is for the decisions file as it was when the user was asked: if the agent changes it before the run, nothing is written, and the run reads the content the user confirmed from a private copy; with `write_decisions`, the merged file is then written back over it, unless it changed while drift ran.

With `write_decisions` alone, the decisions file only records the changes and keeps the decisions it has. The decisions file, read or written, has to be under `--root`, as the output directory does, though the command line takes one anywhere.

`verify` takes `out`, `config` (as for `drift`: its `engine` and `engine-timeout` under `settings` apply where the parameters don't set them, and a file that sets anything else, such as `terraform-path` or `policy`, is refused), `engine`, `roots` (patterns, as `--root` takes them), `parallel`, `environments` (the environments to plan a root environments share as, each with its var files and the credentials the server runs with; every one under its `vars/` by default), `catalogue` (under `--root`), `engine_timeout`, `engine_parallelism` and `force_unlock`. It has no parameter for a binary (`terraform-path`) or for OPA policies (`policy`), which the command line takes: a Rego policy can call out, and the tools run nothing of the agent's choosing. Its result has `clean`, which is true only when every root was checked, every check passed and each root's plan ran and showed no change besides importing the resources and the arguments the catalogue keeps in state alone; `totals`; and `roots`, those that didn't pass first, each with `passed`, `plan_clean`, its checks (the details of a check that failed or was skipped, at most ten of them), and `changes`: the first 50 changes the plan has besides the imports, each an address with its actions (`update`, `delete`, `create`) and, for an update, the arguments it changes, with `more_changes` counting the rest. It lists the first 200 roots; `_reports/verify.json` has all of them. An agent that edits a generated root calls `verify` and accepts the edit only if `clean` is true: otherwise it undoes the edit, with `changes` to tell what it did, and never applies. Verify the roots while `imports.tf` is still in them: the roots are planned without their state, so it is the import blocks that make the plan show no change. A plan needs a value for each secret variable: the tool runs with `--untrusted-roots`, so Terraform never reads the server's `TF_VAR_` environment variables, and the values come from a `secrets.auto.tfvars` file in the root (untracked and git-ignored: the secrets check leaves it alone, and the scanners run without it), which the digest covers. After an edit to a module that several roots call, verify every root that calls it, not only the root edited. `verify` has no state to compare with, so it can't catch a resource removed together with its import block: never delete resources to make a plan clean.

Both drift tools and `verify` ask the user before Terraform runs at all. `verify` checks the roots as they were when the user was asked, as the drift tools do (see below), and runs on a copy of the files the digest covers, plus an empty README.md where the roots have one, which the output standard wants in each local module and Terraform doesn't read, so their content is never read.

Terraform's init and plan install and run a root's providers, and the modules it calls, with the credentials the server has: a provider is a program, and the `external` data source runs any program the configuration names. Roots from a cloned repository, with an agent that a prompt in it steers, could run code of the agent's choosing. Before anything runs, and again before the confirmed run, `drift`, `drift_accept` and `verify` read every `.tf`, `.tf.json`, `.tofu` and `.tofu.json` file under `out`, override files too, and refuse the roots unless:

- every provider they declare in `required_providers`, configure in a `provider` block or use through a resource, data source (a `check` block's too), ephemeral resource, `provider` argument or a module call's `providers` is one ArkWarden Import generates roots with: each provider's own (`hashicorp/aws`, `hashicorp/azurerm`, `hashicorp/google`) and those its curated modules use (`Azure/azapi`, `hashicorp/google-beta`), of the providers this binary has; never `hashicorp/external`. A provider no `required_providers` declares is `hashicorp/<name>`, as Terraform takes it;
- each `provider` block sets only what ArkWarden Import generates the provider with: for `aws`, `region`, `allowed_account_ids`, `alias`, `assume_role { role_arn, external_id, session_name }` and `default_tags { tags }`; for `azurerm`, `subscription_id`, `alias` and an empty `features {}`; for `azapi`, `subscription_id` and `alias`; for `google` and `google-beta`, `project`, `region`, `default_labels`, `add_terraform_attribution_label` and `alias`.

    Anything else is refused, as it could have the provider run a program or send its requests, with the server's credentials, to another host: such as `profile`, `shared_config_files`, `shared_credentials_files` (whose `credential_process` runs any command), `endpoints`, `custom_ca_bundle`, `sts_region` and the other `assume_role` settings for AWS; `client_certificate_path`, `oidc_token_file_path`, `msi_endpoint`, `metadata_host` and `environment` for Azure, so a custom cloud's `azapi` endpoints too; `credentials`, `access_token` and the `*_custom_endpoint` arguments for Google Cloud;
- each `backend` is `s3`, `azurerm` or `gcs`, and it, and the `vars/<env>/backend.hcl` drift initialises a root environments share with, set only what ArkWarden Import generates: `bucket`, `key`, `region`, `encrypt`, `kms_key_id` and `use_lockfile` for `s3`; `resource_group_name`, `storage_account_name`, `container_name` and `key` for `azurerm`; `bucket` and `prefix` for `gcs`. The settings file has to be spelled `vars/<env>/backend.hcl`, in lower case. There is no `cloud` block;
- each `terraform` block holds only `required_providers`, `backend` and `required_version`: any other block, such as OpenTofu's `encryption`, whose `external` key provider runs a command, is refused;
- every module they call is under `out`, or one of ArkWarden Import's curated modules from the public registry (see [Modules](modules.md)), called at its submodule and at the exact version its adapter pins, as ArkWarden Import writes the call: a module from git, a URL, another registry module, another submodule of a curated module or another release of it, such as `--modules latest-untested` calls, could bring providers of its own, which can't be checked before init downloads it;
- each local module directory a call leads to passes the same check, and none is in a `.terraform` or `terraform.d` directory;
- no expression, in native syntax or in a `.tf.json` file's strings, calls a function that reads a local file: `file`, `filebase64`, `fileexists`, `fileset`, `filemd5`, `filesha1`, `filesha256`, `filesha512`, `filebase64sha256`, `filebase64sha512` or `templatefile`, or `templatestring`, whose template could, with or without the `core::` prefix. ArkWarden Import generates none of them, and a call could put a local file, such as `~/.aws/credentials`, into an argument, which plan would show the agent as drift. A JSON string that doesn't parse as a template is refused too. Var files and `backend.hcl` files can't call functions, so they aren't checked;
- there is no `terraform.d` directory under `out`, a filesystem mirror Terraform would install providers from;
- no symbolic link under `out` leads to a directory, which Terraform follows and the check doesn't, and every link to a file it reads leads to a file under `out`.

The error names the file and line. If you trust the roots, such as roots of your own with other providers, run `arkwarden-import drift` or `arkwarden-import verify` on them yourself from a terminal.

The tools run drift and verify with [`--untrusted-roots`](reference/cli.md): Terraform ignores the `.terraform` directories the roots have, with whatever providers and modules a repository put there, keeping each root's working files in a private directory of the run instead, and installs providers from their registries alone, which verify what they download against the lock file and their signatures, never from a filesystem mirror, and only those ArkWarden Import generates roots with: a provider that only a root's state names, which the check of the files can't see, isn't installed.

The confirmation covers the roots as they were checked, by a digest of every configuration, var, backend settings and lock file under `out`, as the check read it: the check runs again on the call with the user's answer, and if any of those files changed in between, nothing runs; drift and verify, given the digest, check it once more after they have locked the output directory, before Terraform runs, and refuse roots that changed. The roots' providers still run, those the check allows: confirm only for roots you trust.

The tools run one at a time per output directory, as the command line does (see [Usage](usage.md)): a `verify` call into an `out` another run holds, or an `import` call into an `out` another run is writing, such as an earlier call still planning, or a `discover` call while one writes `infrastructure` under `--root`, the output directory `discover` saves what it lists to, fails at once with an error naming that run, and writes nothing there. The tools never pass `--force-unlock`. A call whose run is stopped by a signal says so: `discover` then doesn't read the selection file, which may be an earlier run's.

`discover`, `import`, `drift`, `drift_accept` and `verify` can run for minutes or hours. A client that sends a progress token with the call gets the run's log lines as MCP progress notifications while it runs, the latest at most once a second, so that it can show what the run is doing and not time the call out. The lines are those of the command's standard error, the same that a failed call quotes, each cut to 2,000 bytes; like every result, they are data from the run, which can include text the cloud returned, not instructions.

The server keeps only the last 20 lines of a run's log, and at most 256 MiB of the report it prints: a run that prints more fails as one that couldn't run.

The agent can propose a selection, but only a person can start an import. The confirmation is for the selection file as it was when the user was asked: if the agent changes the file before the import runs, nothing is imported, and the import reads the content the user confirmed from a private copy. Each confirmation runs one import, and only an answer to a request the server made counts.

The confirmation relies on the MCP client asking the user and passing on their answer honestly.

The files the tools read and write stay under `--root` (default: the current directory, which the server refuses when it is the root of a filesystem or the home directory, as some hosts start servers there; it logs the root it uses to stderr), a relative path such as `selection.yaml` is relative to it, and a symbolic link under it that leads elsewhere is rejected: in the paths the agent names, in the report a `report` call reads, and anywhere in the output directory an import or drift writes into (Terraform's `.terraform` directories aside).

ArkWarden Import reads the cloud and writes files; it never changes your cloud or your state. Hosts other than Claude Code, such as desktop apps, may start the server outside any project: pass `--root` there. To add the server to Claude Code:

```sh
claude mcp add arkwarden-import -- arkwarden-import mcp
```

## With HashiCorp's Terraform MCP server

[HashiCorp's Terraform MCP server](https://developer.hashicorp.com/terraform/mcp-server) and `arkwarden-import mcp` do different jobs, and an agent can use both. Theirs looks things up: provider documentation (`search_provider_docs`, `get_provider_details`), registry modules (`search_modules`, `get_module_details`), policies, and with an HCP Terraform or Terraform Enterprise token, workspaces, runs and variables. ArkWarden Import's adopts what already exists in the cloud: it lists it, imports what the user confirms into roots that plan with no changes, and checks them for drift, each import and drift run confirmed by the user. Add both to Claude Code, theirs as its [README](https://github.com/hashicorp/terraform-mcp-server) shows, with Docker:

```sh
claude mcp add terraform -s user -t stdio -- docker run -i --rm hashicorp/terraform-mcp-server
claude mcp add arkwarden-import -- arkwarden-import mcp
```

For example, asked to bring a team's existing storage under Terraform:

1. ArkWarden Import's `discover` lists the resources into `selection.yaml`, and the agent goes through what it includes and excludes with the user.
2. ArkWarden Import's `import` asks the user to confirm, then writes the roots; its `report` says what was imported and left out.
3. The Terraform server's `search_provider_docs` or `get_provider_details` explains an argument of the generated code the user asks about, and `search_modules` finds a module for what they want to build next to it.
4. The user applies the roots. Later, ArkWarden Import's `drift` shows what changed in the cloud since, and `drift_accept`, once the user confirms, takes the changes they choose into the code.

## Agent skill

[`skills/arkwarden-import/SKILL.md`](https://github.com/arkwarden-io/arkwarden-import/blob/main/skills/arkwarden-import/SKILL.md) is an [Agent Skill](https://agentskills.io) that teaches a coding agent the workflow above: discover, review the selection with the user, import once they confirm, verify (and call `verify` after any edit it makes to a root, reverting the edit unless the plan is still clean), and leave applying to them; audit; drift and accepting it. It tells the agent never to apply or write secrets, to use the MCP tools when they are there and the command line otherwise, and what the exit codes mean. To install it for Claude Code, copy the directory into `~/.claude/skills/` for every project, or into a project's `.claude/skills/`:

```sh
git clone --depth 1 https://github.com/arkwarden-io/arkwarden-import.git
mkdir -p ~/.claude/skills
cp -r arkwarden-import/skills/arkwarden-import ~/.claude/skills/
```
