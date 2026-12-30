# Usage

```text
arkwarden-import discover <provider> [flags]     list resources into a selection file to review
arkwarden-import pick --selection <file>         review a selection file in the terminal
arkwarden-import <provider> [flags]              generate configuration for what a selection includes
arkwarden-import services <provider>             list the provider's services
arkwarden-import verify [output-directory]       run the verification gate on generated roots again
arkwarden-import drift [output-directory]        find what changed in the cloud since the roots were applied
arkwarden-import estate [output-directory]       rank what nothing manages, from what discover listed
arkwarden-import report [output-directory]       print an import's report again
arkwarden-import bootstrap --config <file>       write a root that creates the state storage
arkwarden-import mcp                             serve arkwarden-import to AI agents over MCP
arkwarden-import version
```

`arkwarden-import import <provider>` still works, as a hidden alias of `arkwarden-import <provider>`, but nothing here uses it. In this guide, "an import" means running a provider command such as `arkwarden-import aws`. `-v` means `--verbose` after a provider command, and `--version` on its own. Every flag of every command is in the [command-line reference](reference/cli.md). Providers add flags of their own, such as `--profile` and `--regions` for AWS or `--projects` for Google Cloud: see [AWS](aws.md), [Azure](azure.md) and [Google Cloud](google.md).

## Choosing what to import

An import must say what it imports, so a whole account never comes under Terraform by accident:

```sh
arkwarden-import discover aws --services=vpc,subnet,sg,s3 --regions=eu-west-2 --selection=selection.yaml
# review selection.yaml: set include to false to leave a resource out
arkwarden-import aws --services=vpc,subnet,sg,s3 --regions=eu-west-2 --selection=selection.yaml
```

`discover` lists every resource it finds into the selection file, each marked included or not, with a reason when it is not. These are the defaults.

### What the default selection leaves out

| Left out | Why |
|---|---|
| Resources the cloud creates and manages itself (AWS): the default VPC with its subnets, route tables and internet gateway; default security groups and network ACLs as AWS created them; the security groups EKS creates; service-linked roles; the roles IAM Identity Center creates for its permission sets; Lambda's log groups while they have no retention or KMS key; the SOA and apex NS records Route 53 creates with each hosted zone | Nobody manages them in Terraform. |
| What CloudFormation stacks manage, CDK apps included, with the stack as the reason | Importing them would give them two owners. `--cfn-stack` imports exactly a stack's resources instead (see [Migrating a CloudFormation stack](aws.md#migrating-a-cloudformation-stack)). Global services such as IAM are checked against the stacks of every enabled region. |
| Resources whose tags or labels say another state or tool manages them (see the next list) | The same: two owners. The tag is the reason. |
| Resources a state you pass with `--managed-state` already has | The same. The state file is the reason. |

These tags and labels mark a resource as managed by something else:

- a `ManagedBy`, `managed-by` or `managed_by` tag (any case) naming Terraform, OpenTofu, Pulumi, CloudFormation, the CDK or Crossplane;
- a `Terraform = true` tag;
- CloudFormation's `aws:cloudformation:stack-name` tag;
- the `goog-terraform-provisioned` label the Google provider gives what Terraform creates;
- a tag AWS or a Kubernetes controller gives what it creates and then manages itself (see [What Auto Scaling and Kubernetes create](aws.md#what-auto-scaling-and-kubernetes-create)).

`discover` reads tags only for some types (see [Tags](#tags-in-the-selection-file)). So the import also looks at the tags in the configuration Terraform generates, and leaves out the resources they mark, such as IAM roles, with the reason in the report.

### Overriding the defaults

- Set `include: true` on an entry to import it anyway.
- `--include-owned` imports everything another tool owns, for example to move resources from a state that is lost.
- Rules in the file decide resources `discover` doesn't list, such as ones created since: `exclude: { type: aws_cloudwatch_log_group, id: "/aws/lambda/*" }`. A rule does include what the cloud manages, such as a default VPC. A rule does not include what another state or tool manages, whether a CloudFormation stack, a tag or `--managed-state` says so. Those stay excluded with their reason, and only their entry, or `--include-owned`, includes them.

### Ignoring resources

An ignore list names resources not to import, whatever the selection file says. ArkWarden Cloud keeps one for each account, and you can give it to `discover` and the import with `--ignore <file>` (`ignore` in the configuration file). The file is the JSON document `GET /api/v1/import/ignored` answers, with all its pages in one:

```json
{
  "version": 1,
  "resources": [
    { "provider": "AWS", "account": "123456789012", "type": "aws_iam_role", "id": "arn:aws:iam::123456789012:role/ci-deploy", "alt": "ci-deploy" }
  ],
  "next": null
}
```

`provider` is `AWS`, `Azure` or `GCP`, and `account` the account, subscription or project. A file with another version, another field or only one page of the list is refused. `id` is the ID in a selection entry, or the one the inventory sent to ArkWarden Cloud has, such as an ARN, and `alt`, where the inventory had both, is the other: a resource matches by cloud, account, type and either of the two. Where `id` is an ARN that names a region, `alt` matches in that region alone, so ignoring a function or a table in one region leaves its namesake in another (a hashed ARN names none). The case of an account never counts, and the case of an ID only outside Azure. Where the inventory was made with `--hash-ids`, set `ARKWARDEN_IMPORT_EXPORT_KEY` to the same key.

- An ignored resource is left out whatever `include: true`, `--all`, `--with-dependencies`, a seed or [ownership](configuration.md#ownership-import-only-what-is-yours) say. Its parts go with it, such as a role's attachments and a bucket's configuration. A resource that only shares its name, such as an instance profile named as the role, is not a part.
- Its entry has the reason `ignored in ArkWarden Cloud`, and the report and exports count it as excluded by the selection.
- Taken off the list, the next run that is given the list decides it again. An entry you had included is included again, and your own exclusions are kept: to keep an ignored entry left out whatever the list says, replace its reason with your own, or add a note (a note on an entry whose reason ends `included before` doesn't count). A run without `--ignore` leaves the entries as they are, and an import with [`--policy-fail-on`](#stopping-an-import-on-findings) restores none: run `discover` first.
- A resource that a root in `--out`, or its state, already has stays there, with a warning. To stop managing it, take it out of the code in a pull request.

`--print-accounts` prints the accounts a command would read, one `<provider> <account>` a line, and lists nothing: these are the accounts whose lists to fetch. The [GitHub Action](ci.md) does both for you with `control-plane-url`. Without ArkWarden Cloud, `include: false` on an entry does the same job.

### Other teams' resources

With an [`ownership` section](configuration.md#ownership-import-only-what-is-yours) in the configuration file, `discover` writes each entry's `team`, leaves out what another team owns, and ends with the count per team and how many need an owner decision. In the picker, `t` groups the tree by team, `team:security` shows one team's resources, `team:` shows those with no team, and `unclear` shows those to decide.

### Tags in the selection file

Each entry records the resource's tags (labels on Google Cloud) where `discover` can read them, except that a value that looks like a secret is written as `<redacted>` and a tag whose key is a credential is left out. Rules can match tags too: `exclude: { tags: { env: dev } }` leaves out what is tagged `env=dev`, and `{ owner: "" }` matches resources without an `owner` tag.

On AWS, `discover` reads tags from the Resource Groups Tagging API of each region it lists (us-east-1 for the global services). It finds tags only for resources whose ID is an ARN it lists, or whose ID or name is in the ARN of a common taggable type. IAM roles and users have none, because the API doesn't list them. A bucket's configuration resources (versioning, encryption, ...) follow the bucket.

The selection file has a JSON Schema, [`schemas/selection-v1.schema.json`](https://github.com/arkwarden-io/arkwarden-import/blob/main/schemas/selection-v1.schema.json), which a release also publishes: the line `# yaml-language-server: $schema=...` that `discover` writes at the top of the file makes editors that run the YAML language server check it against the schema.

**Your naming convention.** The import report lists the imported resources whose cloud name the vendor's rule would refuse (see [Names](output.md#names)). To have it list those off your own convention too, add a `naming:` block to the selection file, in the shape ArkWarden Refactor's configuration has:

```yaml
naming:
  preset: [azure-caf, google-blueprint]                   # each vendor's abbreviation must appear in a name
  pattern: "{abbr}-{workload}-{env}-{region}-{instance}"  # or your own convention; it takes the preset's place
  env: [dev, test, prod]
  regions: { uksouth: uks, westeurope: weu, europe-west2: ew2 }
  exempt: ["azurerm_resource_group.legacy_*"]
```

It is report only: it decides nothing about what is imported, nothing is renamed and the generated Terraform is the same. `discover` keeps the block when it updates the file. In a `pattern`, `{abbr}` is the vendor's abbreviation for the type (a pattern with it skips AWS types, which have none), `{workload}` is any word, `{env}` one of `env` or any word, `{region}` the code `regions` gives the resource's location (or any code listed), and `{instance}` digits. A name with no separators also matches the pattern's words run together, as a storage account's must. `preset` takes the names of Microsoft's Cloud Adoption Framework (`kv`, `st`) and Google's enterprise foundations blueprint (`bkt`, `vpc`), each for its own cloud's types. `exempt` takes resource addresses as the report shows them, exact or ending in `*`, and skips them for the vendor's rule too. A name is judged from what the plan already shows, so unknown abbreviations, names too long for a convention and AWS resources named by their `Name` tag (judged by a `pattern` without `{abbr}` only) are counted as not judged, never as off.

In a terminal, `discover` then opens the picker on the file (`--pick=false` skips it); `arkwarden-import pick --selection selection.yaml` opens it again later. The picker shows the resources as a tree, by account and region, then type. You can include or exclude one resource, or a whole type or account at once, and search by type, ID, name, note, reason or tag. `team=web` in the search shows only resources tagged `team` with a value containing `web`, and `team=` those without a `team` tag; several terms must all match.

Each resource shows its owner, the value of the first of the `--owner-keys` tags it has (`owner`, `Owner`, `team` and `Team` by default; `pick` takes `--owner-keys` too, and `discover` hands the picker its own), read from the same tags with no request: `owner:web` shows only what an owner containing `web` owns, and `owner:` what has none. `a` and `n` include or exclude everything shown, so `owner:web` then `a` keeps one team's resources.

Rules in the file that select by `owner` are kept when the picker or `discover` saves it. You can also show only what is new since the last `discover`. A summary keeps count of what is selected, how many roots it makes, and how many resources may become calls of curated modules. `s` saves the file and `q` leaves it as it was. Deciding on a resource marked `new` removes the mark. Once `discover --policy` or the `policy` command has judged the file, a resource the policies found fault with shows `deny` or `warn` and the rules that said so (`deny owner-tag, required-tag`), and the summary counts the selected ones that break policy; the badge is advice and leaves `include` to you (see [Policy before import](#policy-before-import)).

`discover` records each resource's account and region in the file (`scope: aws/123456789012/eu-west-2`), and the service that listed it (`service: vpc`).

`--all` imports everything the default selection includes, without a file. The report lists what was excluded and why.

**By application.** To import one application rather than a service in a region, give `discover` its starting points with `--app`, and it includes them and everything they need:

```sh
arkwarden-import discover aws --services=alb,vpc,subnet,sg --regions=eu-west-2 \
  --app=arn:aws:elasticloadbalancing:eu-west-2:123456789012:loadbalancer/app/web/50dc6c495c0c9188
arkwarden-import discover aws --services='*' --regions=eu-west-2 --app=tag:app=checkout
```

What `--app` takes and includes:

- A seed is a resource's import ID or ARN, or `tag:<key>=<value>` for every resource with the tag (`tag:<key>` for any value; keys and values match exactly, as the listing read the tags). `--app` repeats for more seeds.
- The selection file then includes the seeds and what they refer to, directly or through each other, as the listing says: the subnets and security groups of a load balancer, and the VPC they are in.
- It works from what `discover` lists, as `--with-dependencies` does, so it makes no request to the cloud. List the services the application uses, as what isn't listed can't be found.
- Everything else is excluded with a reason that names the application (`outside the application scope: not tag:app=checkout or what they need (--app)`).
- What the default selection leaves out stays out with its own reason, even for a seed, such as the default VPC, which a resource may refer to: another tool's resources, and the cloud's, stay a data source or a variable.
- `--app-dependents` also includes what refers to the seeds, and what refers to those in turn, such as the listeners and rules of a load balancer. What they refer to, apart from the seeds' own dependencies, isn't added.
- A seed that names no listed resource fails the command with exit code 2 before it writes the file.

Accounts and tags:

- References are followed within an account (a subscription, a project): across its regions and its global services, so a regional resource's global IAM role, or a GCP instance's network, is the application's too when its service is listed (`--services='*'` lists them, as the second example does with IAM). They are never followed to a resource of the same ID in another account, where it names another resource.
- A seed ID names the resource in every account that lists it, and what it refers to is looked for in that account.
- Tag seeds match only resources whose tags are read: some that Terraform's list resources return, listed by their identity, have none read, so `discover` warns, naming their types, when a tag seed is used and some are listed. Name them by ID or ARN, or let what refers to them bring them in.

Running again, and the other flags:

- Running `discover` again with other seeds, or none, works the application out again, marking what changes `new`, and keeps what people decided: an entry with a note, one they excluded, or one they included that the defaults had left out.
- An entry included without a reason goes out once it is outside the application, as it does once another tool manages it, so a re-run with `--app` excludes again what a person had included without a note or a reason. Add a `note` to keep it.
- A file rule doesn't include what the application leaves out, new or listed, as it doesn't include what another tool manages: only the entry does.
- `--id`, `--tag` and `--where` filter what is listed, so they leave out what the application needs: don't combine them with `--app`; it warns when you do.
- An import follows the selection file as before, and `--with-dependencies` adds what the included resources still refer to.

Running `discover` again updates the selection file. Entries keep their decisions and notes, but for the decisions `discover` made itself, which follow what manages each resource now: an entry it included is excluded once a Terraform state, CloudFormation or another tool manages the resource, and one it excluded takes its new reason, or once nothing manages it is decided again by the rules and defaults, marked `new: true` (see [Audit](audit.md#quick-audit-discover)).

Resources that no longer exist are dropped, but only where this run listed: entries of accounts, regions, projects or services it didn't list stay as they were, and so do all the entries it didn't find when it listed with `--id`, `--tag` or `--where`, or when the listing failed in part, as for an account whose credentials expired. So `discover aws --regions eu-west-1` refreshes that region and leaves the rest of the file alone.

New resources are added with `new: true`, decided by the file's rules and defaults. Review those, then remove the mark.

The global services, such as IAM, are kept under the `global` scope, whichever region listed them. An import warns of entries that match no listed resource of the services it lists, such as those of another account or region than it covers.

`discover` also saves what it listed under `<out>/.arkwarden-import`. A provider command with `--selection selection.yaml --reuse-inventory` imports from that saved list instead of listing the cloud again, as long as it covers the same services, region and account. On a large estate, that saves the listing time a second time. Child resources, such as an S3 bucket's configuration, are still read at import.

Resources that Terraform already manages can be left out too, so that nothing is imported twice. `--managed-state` reads existing state and excludes every resource it finds there, with the state file as the reason. It reads state in the format Terraform 0.12 and later and OpenTofu write. State from Terraform 0.11 or earlier (format version 3) is refused. State that another tool wrote in version 3 may not upgrade into a state this reads: import without `--managed-state`, or point it at state Terraform wrote for the resources. For state from old Terraform, run Terraform 0.12 on it, such as `terraform refresh`, to write it as version 4.

### What `--managed-state` can read

| Source | Notes |
|---|---|
| A state file, or a directory of them | Every `.tfstate` file under it. |
| `s3://bucket/prefix?region=...` | Read with the default AWS credentials and `--profile`, unless the source names another with `&profile=...`. The `env:/<workspace>/<key>` objects where the S3 backend keeps other workspaces are read too, at the bucket's root, for the keys under the prefix. `&workspace_key_prefix=...` names another prefix than `env:`. |
| `gs://bucket/prefix` | Read with the default Google credentials. |
| `https://<account>.blob.core.windows.net/<container>/prefix` | Azure Blob Storage, read as the azurerm backend reads it: with `ARM_ACCESS_KEY`, `ARM_SAS_TOKEN` or a service principal's `ARM_CLIENT_*` variables, and otherwise Azure's default credentials, such as the Azure CLI login, which need a data role such as Storage Blob Data Reader. The `<key>env:<workspace>` blobs of other workspaces are read too. The US Government and China clouds use `blob.core.usgovcloudapi.net` and `blob.core.chinacloudapi.cn`. Any other https host is refused, so the Azure credentials go nowhere else. |
| `tfc://<organization>/<workspace>` | The current state of an HCP Terraform workspace. `tfc://<organization>/<prefix>*` reads every workspace whose name starts with the prefix. `?host=` names a Terraform Enterprise host. Uses the token `terraform login` saved, or `TF_TOKEN_<host>`. |
| `backend` | The S3, GCS or azurerm backend from the configuration file (azurerm in the cloud `ARM_ENVIRONMENT` names, as the backend does), so an import run again only picks up what is new. |

### How resources are matched

IDs match the way Terraform reads them: Azure IDs whatever their case, and a type by its other names, such as `aws_alb` for `aws_lb` or `azurerm_virtual_machine` for `azurerm_linux_virtual_machine`.

### What the report shows

The report shows how much of what was discovered Terraform manages, how much another tool such as CloudFormation manages, and how much neither does. It breaks this down by type, and by account and region when the import covers more than one (`scopes` in `report.json`).

State can hold secrets. ArkWarden Import reads it only when asked, keeps only resource types, IDs and addresses, and needs read access to the state for it.

### Errors you may see

The command fails before anything is listed when:

- a source names no bucket, container, organization or workspace;
- a local path isn't there;
- a `--selection` file or `--catalogue` directory doesn't load;
- `--managed-state=backend` has no S3, GCS or azurerm backend in the configuration file to read: `--managed-state=backend needs an S3, GCS or azurerm backend in the configuration file`;
- `--out` is empty;
- `--skip` leaves no service to list.

`discover` fails early too when the selection file it updates doesn't load.

It also fails when a source holds no state once read: a directory without `.tfstate` files, a prefix without `.tfstate` objects, or a workspace pattern that matches no workspace.

`--check` catches all of these (see [Options that go together](#options-that-go-together)).

When part of an estate is already under Terraform, whether written by hand or imported earlier with another tool, point `--managed-state` at that state before importing the rest.

- What it manages is left out, so nothing is imported twice, and the new roots hold only what no state has yet.
- That holds for an entry of the selection file that includes it too: the run leaves it out and warns, naming the entry. Run `discover` again with the same `--managed-state` to update the file.

```sh
arkwarden-import aws --services=vpc,subnet,sg,s3 --regions=eu-west-2 --selection=selection.yaml \
  --managed-state=./existing-roots
```

A run that fails part way, such as on one region, can be run again with `--resume`: roots generated from the same resources and options since then are kept as they are, with their results, also once applied, with `imports.tf` and `moves.tf` deleted, and the roots it didn't finish are generated again from scratch. A kept root whose `.tf` files, `README.md` or `rejected.hcl` were changed, added or removed since (deleting `imports.tf`, `moves.tf`, `README.md` and `rejected.hcl` doesn't count) is still kept, and the report names those files, as its checks didn't see the changes. A `backend.tf` you changed stays as it is, also with `--incremental`: delete it and run again with `--resume` to have the configuration file's backend written. With `--incremental`, a `README.md` you changed stays as it is too, and the report says that it doesn't list what was added: delete it to have the next import that changes the root write it again. The same goes for a root environments share that an import keeps. A shared root changed by hand since it was merged, in its `.tf`, `.tfvars` or `vars/<env>/backend.hcl` files, its `README.md` or its `rejected.hcl`, is never merged again over the changes, with `--resume`, `--incremental` or an import of another environment: where there is nothing new to merge it is kept and the files are named, else it stays as it was and the run fails, naming them. The same happens where merging again would write over a file of yours. Checkpoints go into `<out>/.arkwarden-import`, which `.gitignore` excludes. A root whose checkpoint can't be read, such as one with a git conflict in it, is refused by `--resume`: restore the checkpoint, or pass `--regenerate`.

A root an earlier import finished may be in use, so an import into it is refused, with `--resume` too and once its `imports.tf` is deleted, naming `--regenerate` and `--incremental`; only a root of which no `.tf` file is left is generated again without them. A root directory that already holds `.tf` files no checkpoint says an import wrote, such as an unrelated root, is refused rather than overwritten. So is one with `.tf.json`, `.tofu` or `.tofu.json` files or a `terraform.d` directory, which Terraform and OpenTofu read, and an import never writes, and the import runs Terraform there. And `--resume` and `--regenerate` only remove files from roots a checkpoint says an import wrote.

`--regenerate` generates again, from scratch, the roots that earlier imports wrote into `--out`. Use it after upgrading ArkWarden Import or when you want other options. With `--resume` too, roots generated from the same resources and options are kept. It overwrites what you changed in the files it generates, shared roots included, and the log and report name the files changed since they were generated. A `backend.tf` that no import wrote is kept. Where it generates again a root that a merge set aside, it can't keep files you added there: the report names them, and copies are in `<out>/.arkwarden-import/replaced/`. A shared root merged again in an output without `.arkwarden-import/`, as in a fresh checkout, has no record of your changes: the report says so, and you review the diff.

### What it does

1. **Finds what each root holds.** It matches each resource, by type and import ID, with where the root had it. It takes that from the root's checkpoint, or, for a root an older release generated, from its import blocks. Once the import blocks are deleted, it takes it from what the checkpoint says was imported. That last is a guess: for a resource moved into a module call, only the call is known, and such a resource is never handed over to another root.
2. **Optionally reads the state instead.** With `--managed-state` naming the root's own state (its local `terraform.tfstate`, or where the configured backend keeps it: `--managed-state=backend`), the state says where the root has each resource. What that state has stays in the root, rather than being left out as managed, also what the checkpoint doesn't say the root has.
3. **Generates every root again.** A resource keeps its label while its name still gives it, so that resources added or removed don't move the others. A root that environments share is generated again from its environments' roots, and merged again (see [Merging environments](configuration.md#merging-environments)).
4. **Writes `moved` and `removed` blocks** for resources that end up at another address or in another root (see below).

What a root an earlier import generated has is never left out because another state has it too: it stays in its root, and the log says which state has it. What the state of roots ArkWarden Import didn't generate has is left out, as without `--regenerate`. A root whose checkpoint can't be read fails the command, as what it has can't be told. `--regenerate` doesn't go with `--incremental`.

### What you do afterwards

1. Run `terraform plan` on each root. The next plan says a moved resource "has moved to" its new address, and destroys nothing.
2. Apply the root that **loses** resources first, then the root that **gets** them (see [Applying the roots](output.md#roots-between-which-resources-move)).
3. Delete `moves.tf` in each root once it is applied.

### Moves and removals

| What happened to the resource | What is written |
|---|---|
| It got another address, such as after a rename in the cloud, or a move into or out of the call of a generated local module or a curated one | A `moved` block in the root's `moves.tf`, from where the root had it. A `moves.tf` still there from before is kept, and the new blocks follow on from it. |
| It goes to another root the run generates too: with `--env-tags`, a changed environment tag or a changed `--layout`, or with `environments:` in the configuration file | The root it leaves gets a `removed` block for it in `moves.tf`, with `destroy = false`. The root it goes to imports it. |
| Only some instances of a resource, or only part of a module call, go to another root | A `moved` block first moves each such resource to a resource of the root alone, named `departed_` and what its address was, such as `aws_subnet.departed_vpc_a_0` for `module.vpc.aws_subnet.a[0]`. The `removed` block takes that, because a removed block takes no instance keys and only a whole module call. |
| It is of another name of its type now, such as an `aws_alb` that is an `aws_lb`, or an `azurerm_virtual_machine` that is an `azurerm_linux_virtual_machine` | It keeps its import ID, but no moved block can follow it, as the providers don't move state from one type to another. The root's `moves.tf` gets a `removed` block where the root had it, with `destroy = false`, and the root imports it again where it is now. The next plan forgets it as the one type and imports it as the other, and destroys nothing. If it also goes to another root, it is handed over like any other resource. |

`removed` blocks, with `lifecycle`, need Terraform 1.7 or OpenTofu 1.10. So the root a resource leaves requires 1.10 or later in `versions.tf` while `moves.tf` has them. The other roots keep the release their configuration needs.

A root left with no resources keeps only `versions.tf`, `providers.tf`, `moves.tf` and its README. A root that environments share can end up like that too, if the run puts every resource of every environment in other roots (see [Merging environments](configuration.md#merging-environments)). A resource that goes to a root the run doesn't generate stays where it is, and is left out of the other, as `already in another root of the output`.

### When a root is left as it was

A root is left as it was, with the files it had, and reported as failed, naming the cause, when moved and removed blocks can't follow what changed:

- a resource moved into or out of a call that a module from the registry makes itself, as moved blocks stay within a module package, or one of another name of its type in such a call;
- one of another type now that ArkWarden Import doesn't know as another name of its own, which a plan would replace;
- only part of a call that a module from the registry makes going to another root, as a removed block takes only the whole module call and no moved block reaches into it;
- a resource that generating the root leaves out, such as one Terraform rejects (see [Provider errors](provider-errors.md));
- moved blocks that would conflict, such as a `moves.tf` that moves a resource in a cycle, or that moves one that now goes to another root;
- a root that would lose a resource the import still lists but leaves out, such as one the selection now excludes;
- a root that fails to generate again, such as when its plan fails.

What such a root would hand over is left out of the roots it would go to. Applied on the root's state, its next plan would destroy those resources.

What to do:

| Cause | What to do |
|---|---|
| Conflicting moved blocks | Apply the root and delete `moves.tf` first. |
| The root would lose a resource the selection now excludes | Select it again. Or, to keep it in the cloud without the root, remove it from the root's state first (`terraform state rm`), and run again with `--managed-state` naming that state, which then says what the root has. |

A resource the run no longer lists at all, such as one deleted in the cloud since, isn't counted: the next plan only forgets it.

The state of a root applied without a backend, its `terraform.tfstate`, stays as it is, also when the root is left as it was. Generating the root never reads or writes it, and plans with an empty state instead, as with a backend, whose state an import never reaches. So the root gets import blocks for all its resources again, and its next plan on its state skips those of the resources the state has, moves the resources at other addresses, and changes nothing.

The provider commands, `discover` and `bootstrap` take the output directory as `--out` (`-o`, default `infrastructure`); `verify`, `drift`, `report` and `export`, which read it, take it as `--out` too, or as their argument, as before `--out` existed.

One run writes to an output directory at a time. `discover`, the provider commands, `verify` and `drift` hold a lock on `<out>/.arkwarden-import/lock` while they run, which records the holder's process ID, host and start time. A second run into the same `--out`, from another terminal or an MCP tool call, fails at once, before it lists anything, naming the run that holds it. The lock is the operating system's own, so a run that is killed releases it with its process, and the next run takes it over.

`--force-unlock` writes there anyway, for a run that is stuck, or a file system that can't lock: only pass it when nothing else is writing there. A run also refuses an output directory whose `<out>/.arkwarden-import` is, or holds, a symbolic link, or anything else that isn't a directory or a regular file, naming it, with `--force-unlock` too: a repository it runs on, as `drift` or `import --incremental` do on a clone, could commit one there to have the run overwrite or delete a file elsewhere, such as `~/.ssh/authorized_keys`.

Elsewhere under `--out`, where the roots, modules, report and `.gitignore` go, it refuses a symbolic link to a directory, one to a file outside `--out`, or one that leads nowhere, as `bootstrap` does: a run would write through such a link, or read a file of the user's through it and write it back into a root, for a commit of the output to carry.

A link to a file under `--out`, such as roots sharing a file, is allowed, as is `--out` itself being a link, and the links `terraform init` makes inside `.terraform` directories.

Once the roots are in use, `--incremental` adds what is new to them instead, without changing what they have, their state neither (as in the `terraform.tfstate` of a root applied without a backend).

### What it adds, and where

- **Files.** Each new resource goes after the blocks of the file of its type, such as `network.tf` for a subnet, which keeps the blocks it has as they are, or into a new file of that name. One that has no such file goes into a file of its own, `generated_2.tf`, then `generated_3.tf` and so on.
- **Other blocks.** Its import blocks, variables, locals and data sources are added after the root's own, and nothing new takes a name the root uses.
- **References.** New resources refer to the resources the root has, such as `vpc_id = aws_vpc.main.id`.
- **Tags.** Where the root's `default_tags` (or `default_labels`) are literal values, written there or in a local, new resources don't repeat them. Those without one of them use the provider's second configuration, without `default_tags`, which the root gets if it has none. Where they aren't literals, such as `merge(local.tags, var.extra)`, new resources keep the tags they have in the cloud, and the plan check is skipped (see [How it checks](#how-it-checks)).
- **Modules.** Clusters of new resources can become curated module calls, but they aren't moved into generated local modules.

### How it knows what a root has

A root's resources are found from its import blocks and from the checkpoint of the import that generated it. For roots applied since, with their import blocks deleted, add `--managed-state` too.

A resource another root of the output imports, by its checkpoint, is left out too, as `already in another root of the output`, with that root's path. Each resource goes into one root only. So a root an earlier import generated keeps what it has even where an import now puts it in another root, such as a Google Cloud subnetwork in its region's root, which imports now put in the global root with its network. `--regenerate` hands them over with removed blocks only when it generates both roots.

### Resources an earlier import left out

`--incremental` doesn't try again what an earlier import left out in `rejected.hcl`, as your edits in that file would be at stake. Each run reports it as left out, with the error Terraform gave then, and exits with an error (with `--allow-partial`, with the exit code for a partial import) until you do one of these:

- fix its blocks in `rejected.hcl` and move them into the root: its `import` block into `imports.tf`, its resource into the configuration;
- leave it out with your selection file;
- generate the root again with `--regenerate`, which tries it again and overwrites your edits to the root's files.

### Roots it refuses to add to

A root whose import didn't finish isn't added to: it has no checkpoint of a result or, without a checkpoint, a `generated.tf` but no README. It is reported as failed, and `--resume` generates it again first.

### How it checks

The new resources are generated and planned in a directory of their own first, because planning the root itself would need its state. In the root, the other checks run on the files as merged.

That plan uses the provider configuration ArkWarden Import generates, with the root's default tags where they are literals. Where the root configures a provider otherwise, such as with `ignore_tags`, a variable, or default tags that aren't literals, the plan doesn't show what planning the root would do: the report shows the plan check (G3) as skipped for that root, naming the file and the arguments that differ, never as passed. The import doesn't fail for it, so run `terraform plan` in that root before you apply it. How you sign in (`assume_role`, `profile`, `allowed_account_ids`) may differ.

A rule for roots in use: running a newer ArkWarden Import never upgrades them. `--incremental` generates what it adds with the provider releases the root's own lock file, `.terraform.lock.hcl`, pins, whatever release the new ArkWarden Import would pick for a new root, and keeps the lock file as it is; `arkwarden-import verify` and `arkwarden-import drift` plan the root with its lock file too, and read the catalogue's entries for the provider release it pins. To move a root to a newer provider, upgrade it yourself (`terraform init -upgrade`, then plan), or generate it again with `--regenerate`, whose `moved` blocks follow resources to new addresses.

### Resources deleted in the cloud since

A resource a root has that has been deleted in the cloud since, so that the root's next plan would create it again, is reported as *no longer in the cloud*. The report names it by address and import ID. You see it in:

- the report (`not_in_cloud` in `report.json`);
- the README of the root, when the run adds to it;
- the log, with how many per root.

A plan of the root also fails while `imports.tf` still has its import block, as there is nothing left to import. To fix it:

1. Delete that block, if it is still there.
2. Either delete the resource's block, and anything that refers to it, and plan; or, if the resource should exist, plan to create it again.

The import changes nothing the root has, unless you pass `--remove-gone`, and doesn't change the exit code either.

### `--remove-gone`

`--remove-gone` goes only with `--incremental`. Each resource reported as gone is taken out of the root:

- its resource block and import block are deleted;
- a `removed` block with `lifecycle { destroy = false }` goes into the root's `moves.tf`, so the next plan makes state forget it and destroys nothing (Terraform 1.7 or OpenTofu 1.10, so `versions.tf` is raised to 1.10 where it needs to be).

Delete `moves.tf` once the root is applied. The report marks what was removed, and the root's README lists it under Moves. A gone resource that a block which stays still refers to is kept, and reported as before. So is one in a root that environments share (see [Merging environments](configuration.md#merging-environments)).

### When a resource counts as gone

As when `discover` drops the entries of its selection file, a resource counts as gone only where this run listed everything of its type. That means:

- in the root's account and region, with the service that lists the type;
- without `--id`, `--tag` or `--where`, `--reuse-inventory` or `--resource-explorer`;
- with no listing that failed in part (tags that couldn't be read aside);
- in roots laid out with `{account}` and `{region}`, as by default.

These are never counted as gone:

- a resource the selection now leaves out: the listing still finds it;
- the types the selection file's defaults or a rule on the type alone leave out whole, as an import skips the calls that would list only those;
- types a listing can't tell about: types the catalogue doesn't know; children such as a bucket's configuration, which follow their parent; Azure types that Resource Graph maps one by one through Resource Manager; and types a listing finds only in part, such as Google Cloud subnetworks in a region's import (the import of `global` lists them), an Aurora global cluster (listed in its primary cluster's region only), or an Azure custom role (listed only while every scope it can be assigned at is in the run).

The roots looked at are those the run adds to and the ones it lists a resource for, and only their resource blocks, not what their module calls hold. Finding what is gone takes no cloud call of its own: it compares the root with what the run listed.

### In a root that environments share

Each gone resource is reported at its address in the merged root, as the environment's (`environment` in `report.json`). With nothing new, the merged root stays as it is, as a plan of it would fail to import what is gone. Where the run adds something new to the merged root, the merge keeps what is gone as it was (its block, its import block and the environment's import ID), and plans each environment without importing what it no longer has, which the plan may create again. What the merged root has keeps its addresses. See [Merging environments](configuration.md#merging-environments).

```sh
arkwarden-import discover aws --services=vpc,subnet,sg,s3 --regions=eu-west-2 --selection=selection.yaml   # marks what is new
arkwarden-import aws --config=arkwarden-import.yaml --services=vpc,subnet,sg,s3 --regions=eu-west-2 --selection=selection.yaml --incremental --managed-state=backend
```

## Policy before import

`discover --policy <dir>` judges each entry of the selection file against your own [OPA](https://www.openpolicyagent.org/) policies, with [conftest](https://www.conftest.dev/) on `PATH`, once the file is written. It makes no cloud call: a policy sees what the file says about an entry, and nothing the cloud would say. That is enough for rules about tags, owners, regions and types. It is not enough for rules about attributes such as encryption, which the provider reads only at import: [preview the generated configuration](#preview-the-generated-configuration) to check those before anything is written to the output, or check them in the generated roots with [`--policy` on `import` and `verify`](output.md#your-own-policies).

A policy is Rego in `package inventory`. Only the selection file is judged with it: `import` and `verify` skip `package inventory` when they run the same directories against the generated roots (see [Your own policies](output.md#your-own-policies)), so one directory can hold both kinds of policy. It sees one entry as `input.resource` (`key`, `provider`, `type`, `id`, `name`, `scope`, `service`, `tags`, `reason`, `include` and `unread`, as [`policy-input-v1.schema.json`](https://github.com/arkwarden-io/arkwarden-import/blob/main/schemas/policy-input-v1.schema.json) describes) and says what is wrong with `deny` and `warn` rules:

```rego
package inventory

import rego.v1

deny contains {"msg": sprintf("%s has no owner tag", [input.resource.id]), "rule": "owner-tag"} if {
    input.resource.include
    not "tags" in input.resource.unread
    not input.resource.tags.owner
}
```

`unread` lists what the entry has no value for: the tags of a resource the `query` service listed, so a rule on tags skips it rather than fail it, as above.

```sh
arkwarden-import discover aws --services=s3,sqs --regions=eu-west-2 --policy=policies
# policy: 12 of 340 selected resources break policy (4 failure, 8 warning)
```

The findings go on the entries, as a `policy` list sorted by rule and message, and a `policy:` block in the header of the file holds a digest of the policy files and of the conftest and OPA releases, so a result that an edited policy or a new conftest would change can be told, and a digest of what the policies saw of the entries (`inputs`), so a hand edit of an entry after the judgement can be told:

```yaml
policy:
  digest: sha256:9f2c...
  inputs: sha256:41ab...
  engine: conftest 0.71.1, OPA 1.21.1
resources:
  - type: aws_s3_bucket
    id: scratch
    include: true
    policy:
      - rule: owner-tag
        level: deny
        message: scratch has no owner tag
        stage: inventory
```

`deny` rules count as failures and `warn` rules as warnings; a resource counts once, as a failure if any of its findings is. The summary counts the entries that are included, and `--format json` prints the same data under `policy`. The findings are advice: they never change `include` and never change the exit code. You decide what to leave out.

To have what breaks a `deny` rule left out for you, add `--policy-exclude=failure` to `discover` or `policy`. Each such entry gets `include: false` and a `reason` naming the rule, such as `policy: owner-tag`; `warn` findings leave nothing out. It is off by default. The exclusion stays until you take it back, as one you made by hand does: later runs keep it even once the policy passes, so set `include: true` and remove the `reason` to import the resource. With it, a policy run that fails while judging is an error (exit 2) instead of a warning.

After editing the file or the policies, judge again, offline: it lists nothing and calls no cloud.

```sh
arkwarden-import policy --selection selection.yaml --policy policies
```

[`examples/policies`](https://github.com/arkwarden-io/arkwarden-import/tree/main/examples/policies) has three policies to start from, each with its own Rego tests: `tags` (an `env` tag is required, `cost-centre` is wanted), `region` (selected resources are in an approved region) and `owner` (an owner or team tag, not a placeholder). They judge selection-file entries only, so they don't fire on generated Terraform.

`policy`, like `discover`, rewrites the whole file, so YAML comments you wrote in it are dropped.

Findings are about an entry as the policies saw it, so they don't outlive a change to it. When `discover` lists again, an entry whose tags, scope, service, `include` or reason changed loses its `policy` list, and the `policy:` block is dropped from the header if any entry was added, changed or dropped; with `--policy` the file is then judged again as a whole. A hand edit of an entry is told by `inputs`, which no longer matches what the policies would see, and `arkwarden-import policy` judges again whatever the header says. Tags whose values look like secrets reach the policies, and so the findings, as `<redacted>`, as they are written to the file. A finding's message is cut to 1000 characters and has no control characters.

`--check` with `--policy` checks that the directories exist, that conftest is on `PATH` and that the policies compile and have a rule in `package inventory`, evaluates no resource, and exits 2 with OPA's error if they don't. Policies that don't compile stop `discover` before it lists. Once the listing is written, the findings are advice and nothing more (but for `--policy-exclude`): if conftest then fails while judging, `discover` logs a warning, says `could not judge` in the summary (`policy.error` with `--format json`), leaves the file as it listed it and exits as it would without `--policy`.

### Stopping an import on findings

`import --selection <file> --policy <dir>` judges the same entries with the same policies before it reads anything from the cloud, judges what it listed before it generates anything when `--policy-fail-on` or `--policy-fail-on-unjudged` can stop it, and puts what they found into the report's "Policy before import" section (`policy` in `report.json`). `--policy-fail-on` says when that stops the import:

```sh
arkwarden-import aws --selection selection.yaml --policy policies --policy-fail-on=failure
```

| `--policy-fail-on` | The import stops, with exit code 6, when a selected resource has |
|---|---|
| `never` (the default) | Nothing: the findings are listed in the log and the report, and the import goes on |
| `failure` | A finding of a `deny` rule |
| `warning` | A finding of a `deny` or a `warn` rule |

An import stopped by the entries of the file lists, reads and generates nothing, so no call is made to the cloud and no credentials are resolved: it exits 6 with `policy findings on selected resources; nothing generated`, the findings, and the path of the report, which it still writes into `--out` (`exit_code` 6 and `policy.stopped` in `report.json`). A resource the policies say nothing about, such as one whose tags weren't read and whose rules skip it (`unread`), has no finding and doesn't stop the import by itself. The summary counts the selected entries whose tags weren't read (`unjudged` in `report.json`), and `--policy-fail-on-unjudged`, off by default, stops the import with exit code 6 when there is one, whatever its findings and whatever `--policy-fail-on` says. It counts them even if none of your rules reads tags, and needs `--policy` and `--selection` as `--policy-fail-on` does, with the same limits on the selection file. Policies that don't compile, or no conftest, are exit 2 before anything is listed, with or without `--policy-fail-on`, and `--check` finds them.

The gate judges the entries of the selection file that include a resource, with the policies as they are now: it never takes the findings the file stores, which anyone who edits the file could delete, so it always runs the policies again (the file is not rewritten). Once it has listed, a gated import judges again, what the selection takes in of the listing: what a rule with `include`, `defaults.include: true` or `--with-dependencies` adds is judged too, with the tags the listing read. It lists every account before it judges, so a finding in one leaves no root generated in any; it then exits 6 with `after_listing` true in `policy`. Resources that come with another, such as a bucket's versioning, are not judged on their own.

`--policy` on an import has always checked the generated roots too, in the verification gate (G5), and the same directories do both, each with its own rules: `package inventory` rules judge the selection, and the rules of other packages judge the roots' HCL. Policies with no rule in `package inventory` leave an import without `--policy-fail-on` as it was (it logs that the selection isn't judged); with `--policy-fail-on` they are an error, since a gate that judges nothing would pass everything. conftest evaluates every package against the roots in G5, so write an inventory rule that only means something for an entry, as the example above does with `input.resource.include`, so that it finds nothing in HCL.

`discover` and `policy` only report, so they have no `--policy-fail-on` flag. A `policy-fail-on` setting in a configuration file shared with `discover`, as the Action passes one file to both, is left alone by `discover`. Over MCP the import tool takes no policy directories: its confirmation says what the selection file records of the policies' last judgement, as recorded in the file and not verified, and that this import neither checks nor stops on it.

### Preview the generated configuration

Policy preview is experimental: it may change or be removed in any release (see [Stability](reference/stability.md#experimental-features-and-unstable-formats)).

`import --selection <file> --policy <dir> --policy-preview` runs rules about attributes before anything is written to `--out`. It imports the selection as any import does, with the same calls to the cloud, but into `<out>/.arkwarden-import/preview`, and writes what the policies find onto the entries of the selection file, with `stage: generated`. Review the file, set `include: false` on what you don't want, and import with `--resume`:

```sh
arkwarden-import aws --services=s3,sqs --regions=eu-west-2 --selection=selection.yaml --policy=policies --policy-preview
# review the findings on the entries of selection.yaml
arkwarden-import aws --services=s3,sqs --regions=eu-west-2 --selection=selection.yaml --policy=policies --resume
```

- The findings are those of your rules outside `package inventory`, as the verification gate runs them ([Your own policies](output.md#your-own-policies)). Policies with `package inventory` rules alone are refused. They are advice: they change no `include` and no exit code. `--policy-fail-on` still judges the entries with your `inventory` rules only, as on any import.
- With the same flags and an unchanged selection, `--resume` takes each root from the preview and reads none of its resources again; it still lists, so add `--reuse-inventory` to both runs to import from what `discover` listed. Leaving a resource out changes what the other roots of its account and region may refer to, so those are generated again. A new preview keeps the unchanged roots of the last one. `--resume` takes a root from the preview only into a directory no import has written. It takes it only as the preview wrote it: each root is sealed with a key in your user cache directory (`arkwarden-import/preview.key`), so one that was edited since, came with a checkout or was generated on another machine or runner is generated again. A preview removes from its directory whatever isn't a sealed root.
- Policies don't see inside modules: resources the roots write as module calls, as `--modules registry`, the default, may do, get no finding, and the log says how many. Pass `--modules none` to both runs to have every resource judged.
- A finding about a resource with no entry, such as one that comes with another, or about no resource, is in the log and in the preview's report, `<out>/.arkwarden-import/preview/_reports/report.md`, not in the selection file.
- A later `discover --policy` or `arkwarden-import policy` judges the entries afresh and drops the `generated` findings.
- `--all`, `--regenerate` and `--incremental` don't go with `--policy-preview`, and it isn't a setting of the configuration file. The preview's directory holds configuration of your resources, as the output does: delete it when you no longer need it.

## Public access

`--check-public-access`, on `discover` and `import`, works out which virtual machines can be reached from anywhere on the internet at their own address, and on which ports. It is off by default, and off it changes nothing and makes no request. It checks `aws_instance`, `azurerm_linux_virtual_machine`, `azurerm_windows_virtual_machine`, `azurerm_virtual_machine` and `google_compute_instance`.

Each machine is one of:

- **yes**: on at least one network interface, it has a public address, and every filter in front of it lets everyone (`0.0.0.0/0` or `::/0`) in on at least one TCP or UDP port. ICMP alone does not count.
- **no**: that is ruled out for every interface, over IPv4 and IPv6: it has no public address, or a filter or, where routes are read, the route lets nobody in from everywhere.
- **unknown**: anything else, such as a rule, a route or a network that could not be read or is not understood. It is never counted as no.

What is read, and what is unknown besides:

| Cloud | Filters and routes read | Unknown, for example |
| --- | --- | --- |
| AWS | The security groups, the subnet's network ACL, and its route table (its own, or else the VPC's main one), which must send the default route to an internet gateway, with no route for half of the internet (`0.0.0.0/1`, `128.0.0.0/1`, `::/1` or `8000::/1`) elsewhere | A stopped instance that gets an automatic address back when it starts; a rule for a prefix list; a default route to a firewall endpoint, an instance, a network interface or a transit gateway; a route for half of the internet to anything but an internet gateway |
| Azure | The network security groups of the subnet and of the interface, with their default rules, and the subnet's route table. With no group at all, a Standard address is closed and a Basic one open | A machine in a load balancer's pool (by its network interface or its private address) or NAT rule that is not open at its own address; a default route to anything but the internet; a virtual network that Virtual Network Manager's security admin rules apply to; a rule for another service tag, such as `AzureCloud` |
| Google Cloud | The hierarchical firewall policies, the VPC firewall rules and the global and regional network firewall policies, in the order the network sets. Routes are not read | A policy rule that could let everyone in and selects by region, FQDN, address group, threat list or secure tag |

On every cloud, a rule for a range wider than a /8 that is not everyone is unknown too. A stopped machine that keeps its public address is judged like a running one.

It does not cover reach through a load balancer, NAT rule, gateway, firewall appliance, CDN or bastion, load balancers and databases themselves, storage, serverless URLs or Kubernetes endpoints, the operating system's own firewall, whether anything is listening on a port, or anything the run did not list (`--services`, filters and regions). Uniform-mode scale set instances, AKS nodes in scale sets included, are not checked. Outbound rules and AWS's VPC Block Public Access are not read, and a deny narrower than everyone is ignored, so the answer errs towards yes.

It uses what the run lists anyway, and makes no request for each machine. The requests it adds, only where there are machines to answer for:

- **AWS**: where `--services` leaves out `sg`, `subnet`, `route_table` or `nacl`, that collection once for the region (`ec2:DescribeSecurityGroups`, `DescribeSubnets`, `DescribeRouteTables`, `DescribeNetworkAcls`).
- **Azure**: one Resource Graph query for the subscription, when a machine has a public address. Machines are answered for when `resource_graph` lists them, and are unknown otherwise. A load balancer outside `--resource-group` is not listed, so a pool that names a machine's private address there is not seen.
- **Google Cloud**: for each network of an instance with an external address, the network and its effective firewalls, and the effective firewalls of each region with such an instance; and the list of instances, where no service read it.

The answers are kept in `<out>/.arkwarden-import/exposure/`, one file for each account or project and region, which only you can read. A file holds each machine's ID, the answer, the open ports and, for unknown, the reason; no rule and no IP address. A later run without the flag removes them. `import --reuse-inventory` takes the answers `discover --check-public-access` saved, and lists again where it saved none. The log gives counts only, and the report says nothing of it. [`export`](export.md#public-access-labels) puts the answers, without the reasons, into the OCSF inventory.

## Services

A provider lists its resources service by service, and `--services` (`-s`) says which services: `--services=vpc,subnet,sg,s3`. Every provider command and `discover` needs it, on the command line or in the [configuration file](configuration.md). `--services='*'` stands for all of the provider's services except the opt-in ones (quote the `*` so the shell leaves it alone). `--skip` then leaves services out, whether they were named one by one or through `*`:

```sh
arkwarden-import discover aws --services='*' --skip=iam,organization --regions=eu-west-2
```

`arkwarden-import services <provider>` prints a provider's services, and the [services reference](reference/services.md) gives the Terraform types each one lists. A service name the provider doesn't have fails like a service that can't be listed.

Azure's opt-in services are listed only when `--services` names them: those that list what `resource_graph` lists already, each one kind of resource through Resource Manager, such as `virtual_network`, and `diagnostic_setting`, which takes a request for each resource it lists the diagnostic settings of (see [Azure](azure.md#diagnostic-settings)).

A service such as `diagnostic_setting` that lists from what the other services listed lists once they are done. AWS's opt-in services are those of services at end of support, WAF Classic and MediaStore (see [AWS](aws.md#services-at-end-of-life)).

Services are listed several at a time (`--list-parallel`, 4 by default). One that fails is left out of the output and reported, and the run exits with 1, or with 3 under `--allow-partial` (see [Exit codes](output.md#exit-codes)). One that listed but failed on a part, such as `route53` when the records of a hosted zone fail to list, keeps what it listed, and is reported and sets the exit code the same way.

So does one that takes longer than `--list-timeout` (30 minutes by default): it stops, and what it listed by then is imported. After a listing that failed in part, nothing counts as gone from the cloud: the selection file keeps the entries the run didn't find, and `--incremental` reports nothing as no longer in the cloud.

So do tags that fail to read, as when `tag:GetResources` is denied: selection rules by tag, owner detection, `{env}` layouts and the report's counts by tag would miss them, so the run goes on with what it has but doesn't pass as complete.

## Listing through Terraform

Every provider has an opt-in `query` service that lists resource types no other service lists through Terraform's own list resources (`terraform query`, Terraform 1.14 or later). `--query-types` names the types, and `--services` must name `query`:

```sh
arkwarden-import discover aws --services=query --query-types=aws_flow_log,aws_dsql_cluster --regions=eu-west-2
```

The types must be the provider's, and have a list resource in the provider release the generated roots pin (`terraform providers schema -json` lists them under `list_resource_schemas`). A type another service lists, as the [services reference](reference/services.md) has it, is refused, with the service to name instead: that service reads what the generated configuration needs, such as tags. Where another service of the same run lists a type after all, as Azure's `resource_graph` can list any type Resource Graph returns, the `query` service's resources of that type are left out, and the log says so.

A type whose list resource needs arguments ArkWarden Import has no value for, such as `aws_api_gateway_resource`'s `rest_api_id`, is refused too (`azurerm_virtual_network` needs `--resource-group`), and so is the `query` service with `--engine=tofu`, as OpenTofu has no `terraform query`.

`--query-types=@catalogued` names a preset instead: the list resources that no service lists, that need no argument and that the [catalogue](catalogue.md) knows, less those the block of a listed type writes itself, such as a queue's policy. It is generated from the newest provider releases the roots can pin, and is short: today two AWS types, `aws_flow_log` and `aws_iam_openid_connect_provider`, and none for Azure or Google Cloud, where naming it alone fails. It combines with types of your own, and a preset type that the run's release has no list resource for is left out.

Each type takes one list call in each account and region, subscription or project, and more where a list has several pages, whether it finds anything or not, so name only the types you expect to have. `discover` says how many calls it will make before it makes them (`query: 2 types x 3 scopes = about 6 list calls`), and `--check` says so without listing anything; with `--format=json`, both give it under `query` (`types`, `scopes`, `list_calls`). Where only the cloud knows the scopes, as with `--organization`, `--folders`, `--management-group` or `--cfn-stack`, `--check` gives no total and names the flag (`scopes_from`).

The `query` service lists in the same account and region, subscription or project as the other services, with the credentials Terraform is given for the import, and keeps only what belongs there: on AWS, the global import takes the resources whose identity has no region; on Google Cloud, a region's import takes those in the region or its zones, and the global one the others; on Azure, `--resource-group` keeps that group's.

Terraform runs in a private directory under `<out>/.arkwarden-import`, removed when the listing is done, with the provider release the generated roots pin, so that the roots import with the release that listed: the newest, unless a curated module that what the other services listed may be called in holds it back (see [Modules](modules.md)). The `query` service lists once the other services are done, for that.

Terraform is asked for identities only, not the resources' attributes, and the import brings each resource in by its identity (`import { identity = { ... } }`), which needs Terraform 1.12: the plan reads each resource anyway. The run then uses Terraform 1.14 or later throughout, from `PATH`, `--terraform-path` or a download.

A resource listed this way has its identity's attributes as its ID in the selection file, such as `account_id=123456789012,name=/app/logs,region=eu-west-2`, and `--id` takes it whole and `--where` filters on its attributes (see [Filtering](#filtering)); Terraform's list resources return no tags.

On AWS, ArkWarden Import reads tags for these resources from the Resource Groups Tagging API, in the same calls that read them for the rest, with none per resource. It finds a resource by the ARN in its identity, or, where the [catalogue](catalogue.md) says how the type's ARNs are made, by the one ID or name the identity holds. A resource whose tags it reads is filtered by `--tag` and judged by tag rules, environment tags and owner keys as any other. The tags of the rest stay unread, which includes resources the API lists no tags for, such as untagged ones, IAM's and those whose identity has several names. On Azure, the tags come from Resource Graph: from what the `resource_graph` service read, where it lists in the same run, else from one paged query of the subscription or `--resource-group`, with none per resource. A resource is found by the subscription, resource group and names in its identity, and its type; IDs match whatever their case. The tags of the rest stay unread, which includes untagged resources, those Resource Graph doesn't index and every one on a cloud without Resource Graph. On Google Cloud the tags of all of them stay unread. `--tag` leaves in a resource whose tags weren't read.

A selection file's rule on tags that matches such a resource otherwise can't be told to match: it excludes it, with the reason `excluded by a rule in the selection file on tags, which weren't read for it`, until its entry includes it or a later rule without tags decides it. Environment tags, `--env-tags` or the configuration file's environments split by tags, can't place it: it goes where resources without them do, and the report warns of it.

What its tags say manages it, such as a `ManagedBy` tag, the import finds in the configuration Terraform generates, as for IAM roles (see [Choosing what to import](#choosing-what-to-import)); `discover` doesn't see it. `--managed-state` leaves it out when a state, written by Terraform 1.12 or later, has its identity.

Each list returns at most 10,000 resources. A list that reaches the limit, or fails, such as one Terraform is refused, is reported for its type, and the run doesn't pass as complete, as with a service that listed in part; the other types' resources are kept.

## Running in parallel

Two flags set how much of an import runs at once:

| Flag | Default | What runs at once |
|---|---|---|
| `--list-parallel` | `4` | the services listed for one account and region, subscription or project |
| `--parallel` | `1` | the accounts, subscriptions or projects, and their regions, imported together; the limit counts all of them, so `--parallel 4` never runs more than four at once |

`--parallel` stays at 1 by default because each account, subscription, project or region it runs at once has a Terraform of its own, with its provider loaded, so memory use grows with it. Listing is quick next to generating: in an AWS region, listing takes seconds and generating its roots takes minutes. So the time `--parallel` saves is close to the generate time of every region or account beyond the first, which makes it worth raising for an import of many regions or accounts:

```sh
arkwarden-import aws --services='*' --regions=eu-west-1,eu-west-2,us-east-1 --all --parallel 3
```

Start at 2 to 4 and watch the machine's memory, more on a large machine. The global services and those only in us-east-1 (AWS) and a project's first region (Google) are still imported first, on their own, as the other regions refer to them. The output is the same whichever `--parallel` is set, and the report keeps the order of `--regions`.

Lower `--list-parallel` when an API throttles the listing, as the requests of every service listed at once count towards the same limits.

## Filtering

`--id`, `--tag` and `--where` keep only some of what the services list. Each can be given several times, and the selection file and the picker still decide among what passes. Values are separated by commas.

**IDs.** `--id <type>=<id>[,<id>...]` keeps only the resources of that type with one of those IDs, as the lister recorded them: a VPC's ID on AWS, a bucket's name, a full resource ID on Azure. The type is the Terraform type without the provider's prefix: `vpc` for `aws_vpc`, `virtual_network` for `azurerm_virtual_network`, `storage_bucket` for `google_storage_bucket`. A type the provider doesn't list, such as a misspelling or the prefixed `aws_vpc`, fails the command before anything is listed, naming the nearest types. So does a `--services` or `--skip` name that is no service, with the nearest service names.

```sh
arkwarden-import aws --services=vpc,subnet --regions=eu-west-2 --all --id=vpc=vpc-0a1b2c3d,vpc-4e5f6a7b
arkwarden-import google --services=cloud_asset --projects=my-project --all --id=storage_bucket=my-logs
arkwarden-import azure --services=virtual_network --all \
  --id=virtual_network=/subscriptions/<subscription>/resourceGroups/web/providers/Microsoft.Network/virtualNetworks/web
```

An `--id` applies to its own type only: the first example keeps every subnet, and an S3 bucket's policy (`aws_s3_bucket_policy`) is a type of its own, which `--id=s3_bucket=my-logs` doesn't narrow. Give an `--id` for each type to narrow, as in `--id=s3_bucket=my-logs --id=s3_bucket_policy=my-logs`. Several `--id` on one type must all match, so to keep several IDs of one type, list them in one `--id`.

The ID of a resource the `query` service lists is its identity, `<key>=<value>` pairs separated by commas (see [Listing through Terraform](#listing-through-terraform)): an `--id` whose every value is such a pair takes them whole, as one ID, such as `--id=flow_log=id=fl-0a1b2c3d,region=eu-west-2`. To keep several of one type, filter on an attribute of their identities with `--where` instead, such as `--where=name=/app/logs,/app/audit`, which applies to every type the run lists.

**Tags.** To choose resources by tag on every service, use the selection file's rules. Rules decide each resource discover adds to the file, so write them before the first `discover`, into the file it will write:

```yaml
version: 1
defaults:
  include: false
rules:
  - include: { tags: { Environment: prod } }
  - exclude: { type: aws_cloudwatch_log_group, tags: { owner: "" } }
  - exclude: { type: "aws_s3_bucket*", name: "*-scratch" }
```

A rule matches by `type`, `id`, `name`, `owner` and `tags`, each a pattern or a list of patterns, in which `*` matches any text; a resource matches when every field the rule gives has a pattern it matches. `name` is the resource's name as the lister records it, the `name` of its entry in the selection file: a queue's, bucket's or topic's name, not its URL or ARN.

A bucket's configuration resources (`aws_s3_bucket_versioning` and the rest) have the bucket's name, so the last rule leaves out the buckets whose names end in `-scratch` with their configuration. The last rule that matches a resource decides it, else the defaults: here everything tagged `Environment=prod` is included, but for its log groups without an `owner` tag, its `-scratch` buckets, and what another Terraform state or tool manages, such as a CloudFormation stack's resources: a rule doesn't include those (see [Choosing what to import](#choosing-what-to-import)).

In a file discover already wrote, each listed resource keeps its decision, and rules decide only the resources it doesn't list yet, such as ones created since. To change those decisions, set `include` on the entries, or find them by tag in the picker. Rules match the tags discover reads, so resources it reads no tags for, such as IAM roles and users on AWS, match only `""` (see [Choosing what to import](#choosing-what-to-import)).

`owner` is who owns the resource, the value of the first of the tags named by `--owner-keys` that it has (`owner`, `Owner`, `team` and `Team` by default; labels on Google Cloud are lowercase), read from the same tags, with no request of their own: `- include: { owner: web }` takes what the `web` team owns, and `- exclude: { owner: "" }` leaves out what has no owner, which a `*` doesn't match. The report names each resource's owner and counts by it (see [Output](output.md)).

**Filtering while listing.** `--tag <key>=<value>[,<value>...]` keeps the resources whose tag has one of the values, and `--tag <key>` those that have the tag at all. `--where <path>=<value>[,<value>...]` does the same for the attribute at a dotted path, as the lister records it, such as `tags.Environment` (what `--tag Environment` filters on). They apply to every type, and save the requests of what they leave out, but only the listers that support them apply them, as they list; the others ignore them, so the import logs a warning for each. Only these AWS listers support them, on tags:

| Service | Example |
|---|---|
| `ec2_instance` | `--tag Environment=prod` |
| `ebs` | `--tag team=web,data` |
| `api_gateway` | `--tag owner=payments` |

A REST API left out by a filter takes its stages, resources, methods and the rest with it. On every other service, filter by tag with the selection file's rules, as above.

## Matching an existing repository

`--match <dir>` points at a Terraform repository your team already has, and the roots follow how it writes Terraform where it says so, instead of only ArkWarden Import's own style. The verification gate checks every root as it checks any other: a root that matches still has to plan with no changes, and what the gate's output standards don't allow stays as ArkWarden Import writes it.

```sh
arkwarden-import aws --services '*' --all --match ../platform-terraform
```

In the [configuration file](configuration.md), it is a setting like the other flags (`settings: { match: ../platform-terraform }`), relative to the directory you run from. `discover` ignores it, and the MCP server doesn't take it.

The repository is read locally, from its `.tf` files, as text: nothing is run, fetched or evaluated, and `.tfvars`, `.tfstate` and `.tf.json` files, which can hold secrets, are never opened. Hidden directories and `node_modules` are skipped, and so is a `.tf` file larger than 256 KiB, nested deeper than 512 levels or with syntax errors: the report lists each as not read. A link to the repository is followed at its root only. Directories called `modules`, `examples` or `tests`, and the ones another directory calls as a local module, aren't roots, so what they require counts for nothing; a repository of nothing but modules counts them all. Where the repository's roots disagree, the rule is the same everywhere: a value one more than half of them have is the repository's, and anything less clear falls back to what ArkWarden Import does without `--match`.

| Matched | From the repository | Kept as it is when |
|---|---|---|
| `required_version` | The Terraform releases its roots require: `>= 1.9, < 2.0`, `~> 1.9` and `>= 1.9` give a root that requires 1.9 or later, or later still where its configuration needs it (see [Files](output.md#files)), and below the repository's upper bound, or the next major release where it has none | The constraint is an exact version, excludes a release, or admits none of what the generated configuration works with; or it excludes the Terraform or OpenTofu that runs the import |
| Provider version | Its `~>` constraint on the provider, such as `~> 6.0`, in place of `~> 6.67`; the dependency lock file still pins the release the roots are generated for | It isn't a `~>` constraint (the output standard pins providers with `~>`), it excludes the release the roots are generated for, or a cap or a module holds the provider below its newest release (see [Files](output.md#files)), which a wider constraint would let the first `terraform init` pass |
| Layout | Every resource in `main.tf`, or a file for each resource type named after it, with the provider's prefix (`aws_s3_bucket.tf`) or without (`s3_bucket.tf`), as the repository's roots with three or more resources have it | The roots lay resources out in different ways, or by concern in files of their own, in which case the files are those of each service, as without `--match` |
| Labels | `this` or `main` for the only resource of a type in a root, in the repository's roots where most such resources have it; an earlier import's `this` or `main` stays, so nothing moves | The repository uses another label, or several; a label that isn't snake_case is reported, and the roots keep snake_case |
| Registry modules | With `--modules latest-untested` only: the version of a module the repository calls that `--modules` would call too: the newest release within the repository's version constraint, where the version its adapter is tested with isn't within it | `--modules latest-untested` isn't set (the report says `untested module version, needs --modules latest-untested`), the repository calls it at several versions, or without one, or no release is within its constraint |

`--match` alone never calls a module version the adapter isn't tested with: it is downloaded by `terraform init`, and its code runs in the plan with the credentials of the import, so it takes `--modules latest-untested` as well. These are versions the repository already runs, but review them. The module call stays only where the plan shows no change, as it does for the tested version; otherwise its resources stay in the root, or in a generated module.

The report says what matched and what didn't, each with why: in the `Matched to your repository` and `Not matched to your repository` sections of `report.md`, and as `match` in `report.json`. `--incremental` adds to roots as they are, with the labels and files `--match` gives its new resources. Adding resources into the repository's own files and modules, instead of into roots of their own, isn't something `--match` does.

## Day to day

Once the roots are applied (see [Applying the roots](output.md#applying-the-roots)), an import is something you run again:

| To | Use |
|---|---|
| Add new resources to the roots | `discover` again, review what it marks `new`, then run the provider command with `--selection` and `--incremental`; once a root's `imports.tf` is deleted, add `--managed-state` (see [Choosing what to import](#choosing-what-to-import)) |
| Find what the roots have that was deleted in the cloud | The provider command with `--incremental`: the report, and the README of each root it adds to, list it as no longer in the cloud, with what to do (see [Choosing what to import](#choosing-what-to-import)) |
| Finish a run that failed part way | The same command with `--resume`: roots generated from the same resources and options are kept, those it didn't finish generated again |
| Generate the roots again, such as after an upgrade | The provider command with `--regenerate`: resources at other addresses get moved blocks, those that go to another root it generates get removed blocks, and a root whose resources go where neither can follow them is left as it was (see [Choosing what to import](#choosing-what-to-import)) |
| Import what `discover` just listed, without listing again | `--reuse-inventory`, with the same `--out`, services and filters |
| Check roots after editing them | `arkwarden-import verify [output-directory]`, before deleting `imports.tf` (see [Verification gate](output.md#verification-gate)); `--root aws/*/eu-west-2` checks only the roots that match. An AI agent calls the MCP server's `verify` tool, which accepts its edit only if the plan is still clean (see [AI agents](mcp.md)) |
| Judge the selection file against your own rules, before importing | `discover --policy <dir>`, then `arkwarden-import policy --selection <file> --policy <dir>` after edits: findings go on the entries, offline and advisory (see [Policy before import](#policy-before-import)) |
| Check the roots against your own rules | `--policy <dir>` on a provider command or `verify`, with conftest installed: your OPA policies run in G5, and what they find is listed, without failing the check (see [Your own policies](output.md#your-own-policies)) |
| See what changed in the cloud since applying | `arkwarden-import drift [output-directory]`: one refresh per root, with read access to the state; it reports which changes the next apply would revert, and changes nothing (see [Drift](drift.md)) |
| Keep what changed in the cloud | `arkwarden-import drift [output-directory] --accept <rule>`, such as `--accept 'attribute=tags.*'`: the cloud's values of the changes the rules accept are written into the code, once a plan of the edited code shows them taken (see [Accepting changes](drift.md#accepting-changes)) |
| Review changes in the cloud one by one | `arkwarden-import drift [output-directory] --write-decisions` writes `drift.yaml`, a decisions file with an entry per change; set each to `accept` or `keep`, then run `arkwarden-import drift [output-directory] --decisions <out>/drift.yaml` (see [Decisions file](drift.md#decisions-file)) |
| See what in an account isn't managed by Terraform, without importing | `discover` with `--managed-state`, then read the selection file; for counts by type, account and tag, `import --all` into a scratch `--out` (see [Audit](audit.md)) |
| Print the report again | `arkwarden-import report [output-directory]`, with `--format json` for JSON |
| Use the result in a script | `--format json` prints the report on stdout, and logs go to stderr; the exit code says whether the import is complete (see [Exit codes](output.md#exit-codes)) |
| Keep what imported when something fails | `--allow-partial`: what failed is left out and reported, and the run exits 3 instead of 1 |
| Import faster | `--parallel` for accounts, subscriptions, projects and regions, `--list-parallel` for services (see [Running in parallel](#running-in-parallel)) |
| Split roots by environment | `--env-tags=Environment`, or `{env}` in `--layout`; `--default-env=dev` puts what no tag places in `dev` instead of `shared` (see [Layout](output.md#layout)) |
| Share one root between environments | `environments:` in the [configuration file](configuration.md#environments): each stack's roots of its environments merge into one root, with each environment's values in `vars/<env>/`; `--merge-environments=false` keeps a root per environment (see [Merging environments](configuration.md#merging-environments)) |
| Share one root between environments in different regions | `stack_regions:` in the configuration file names the regions that are one stack, such as `aws: { eu-west-2: { dev: eu-west-1 } }`, and the region becomes a value of each environment's `vars/<env>/terraform.tfvars` (see [Environments in different regions](configuration.md#environments-in-different-regions)) |
| Check a root environments share | `arkwarden-import verify [output-directory]` plans it once per environment, with its var files; `--environment=prod` plans one, with that environment's credentials. `arkwarden-import drift --environment=prod` checks it for drift likewise |
| Choose what becomes a module call | `--modules`: `registry` (the default), `latest-untested`, `local` or `none`; your own modules go in the [configuration file](configuration.md) (see [Modules](modules.md)) |
| Follow your existing repository's versions, layout and labels | `--match <dir>`: the roots take the Terraform and provider versions, the file layout, `this` or `main` labels and (with `--modules latest-untested`) module versions your repository uses, where it settles them, and the report says what matched (see [Matching an existing repository](#matching-an-existing-repository)) |
| Fold similar resources into `for_each` | `--fold for_each`: three or more resources of one type, in one file, that differ only in literal values become one resource with a `for_each`, where the plan stays the same (see [Folding similar resources](output.md#folding-similar-resources)) |
| Write IAM policies as policy documents | `--policy-style document` (AWS): `aws_iam_policy_document` data sources instead of `jsonencode` calls, where they write the same policy (see [Policy documents](aws.md#policy-documents)) |
| Import less | `--services` and `--skip`, then `--id`, `--tag` and `--where` (see [Filtering](#filtering)) |
| Run on a schedule | The [GitHub Action](https://github.com/arkwarden-io/arkwarden-import/blob/main/action/README.md), which can open a pull request with the result |
| Check drift on a schedule | The [GitHub Action](https://github.com/arkwarden-io/arkwarden-import/blob/main/action/README.md#drift) with `drift: report` or `drift: accept`: it adds `drift.md` to the job summary, sets `drift-found`, and can open a pull request with the accepted edits, alone (`import: "false"`) or with an import |
| Let an AI agent prepare a selection | `arkwarden-import mcp` (see [AI agents](mcp.md)) |

## Options that go together

| Options | Rule |
|---|---|
| `--selection`, `--all` | A provider command needs exactly one of them |
| `discover` with `--all` | Refused: `discover` lists everything, and its `--selection` names the file it writes (default `selection.yaml`) |
| `--services`, `--skip` | `--services` is required, on the command line or in the configuration file; `--skip` leaves services out of it. Both must name services the provider has, or `*` |
| `--query-types`, the `query` service | One needs the other; not with `--engine=tofu` (see [Listing through Terraform](#listing-through-terraform)) |
| `--incremental` with `--resume` | A root whose import didn't finish is generated again, then added to; with `--incremental` alone, such a root is reported as failed |
| `--remove-gone` | Only with `--incremental`: takes the resources reported as no longer in the cloud out of the root, with a removed block (`destroy = false`) in `moves.tf` each, so a plan forgets them from state (see [Choosing what to import](#choosing-what-to-import)) |
| `--regenerate`, `--incremental` | One or the other: `--regenerate` generates the roots again, `--incremental` only adds to them |
| `--regenerate` with `--resume` | The roots generated from the same resources and options are kept, the others generated again |
| `--incremental` with `--managed-state` | A root's import blocks, or the checkpoint in `<out>/.arkwarden-import` of the import that generated it, say what it has; with neither, `--managed-state` is required. The states of the environments of a root environments share, from their `vars/<env>/backend.hcl` or workspaces, are that root's own: what they have isn't left out as managed elsewhere, with `--resume` and `--regenerate` too |
| `--incremental` with `--reuse-inventory`, `--id`, `--tag`, `--where` or `--resource-explorer` | What the roots have that the listing doesn't find isn't reported as no longer in the cloud: such a listing can leave out what is still there |
| `--managed-state=backend` | Needs a configuration file with an `s3`, `gcs` or `azurerm` backend. `--check` catches its absence |
| `--reuse-inventory` | For a provider command: takes what `discover` saved into the same `--out`, if it lists the services with the same `--id`, `--tag`, `--where` and `--query-types`, for the same account and region; otherwise it lists again |
| `--layout` | Starts with `{out}/`, and uses only `{out}`, `{provider}`, `{account}`, `{region}`, `{service}` and `{env}` |
| `--split-threshold` | Not negative; applies only to the default `--layout`, and `0` never splits |
| `--layout` with several scopes | Must contain `{account}`: on AWS with `--accounts` or `--organization`, on Azure with more than one subscription, on Google Cloud with more than one project (or `{provider}/{service}` there) |
| `--merge-environments` | Merges only with `environments:` in the configuration file; set to `true` without them, it is an error. Its roots of a stack must be one per environment, outside the merged root's directory; a stack is the roots of one region, unless `stack_regions:` puts regions in one (see [Environments in different regions](configuration.md#environments-in-different-regions)) |
| A merged stack with `--incremental` | A run with only some of the stack's environments merges the others from their kept roots, unplanned: plan each with `arkwarden-import verify --environment`, with its credentials. Without `<out>/.arkwarden-import/`, as in a fresh checkout, the merged root is told from its files, and the run must have every environment of the stack, and, once the import blocks are deleted, `--managed-state` with their states (see [Merging environments](configuration.md#merging-environments)) |
| A merged stack and a new environment | An environment the merged root doesn't have yet joins it: the stack merges again with every environment, those the run lacks from their kept roots, unplanned. Where that would give what the merged root has other addresses, the new environment keeps roots of its own, and the report says why |
| `--env-tags` with `--layout` | A layout of your own needs `{env}`; `{env}` without `--env-tags` reads `Environment`, `environment`, `Env` or `env` |
| `--default-env` | Needs `--env-tags` or `{env}` in `--layout`, and doesn't go with `environments:` in the configuration file |
| AWS `--accounts`, `--organization` | One or the other; with either, `--assume-role` must contain `{account}` |
| Azure `--subscriptions`, `--management-group` | Combine, and without either the import covers `ARM_SUBSCRIPTION_ID`; `--resource-group` narrows each subscription to those groups, each into roots of its own, so that a `--layout` for several needs `{region}` |
| Google Cloud `--projects`, `--organization`, `--folders` | Combine; at least one is required |
| `--allow-partial` | Turns exit code 1 into 3; an import that can't run still exits 2 |

`--check` checks these rules, and the rest of what a run would check before listing (the flags the configuration file sets, the selection file, the `--managed-state` sources, the `--catalogue` directory, the `--services`, `--skip` and `--id` names, and `--out`), and exits without listing anything: 0 if the run could start, 2 with the error otherwise, such as `arkwarden-import aws --services=vpc --all --check` in a pipeline before the run itself. A provider command takes flags only: an argument, such as `--check` after a `--`, is an error (`unknown command`), with exit code 2.
