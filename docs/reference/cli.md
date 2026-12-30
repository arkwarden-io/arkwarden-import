# Command-line reference

<!-- Generated from the commands by TestGoldenCLIReference in internal/cli/clireference_test.go: don't edit. -->

Every provider's command and its `discover` take the same flags, and flags of its own. This page lists AWS's, Azure's and Google Cloud's; `arkwarden-import <provider> --help` lists any provider's.

## arkwarden-import aws

Generate Terraform configuration for the resources of AWS accounts

```
arkwarden-import aws
```

| Flag | Default | Description |
|---|---|---|
| `--accounts` |  | accounts to import, each through the role --assume-role names |
| `--all` |  | import everything the default selection includes, without a selection file |
| `--allow-partial` |  | keep going when some services or resources fail to import, leaving them out of the output, and exit 3 instead of 1 |
| `--assume-role` | `arn:aws:iam::{account}:role/arkwarden-import-readonly` | role to assume in each account of --accounts or --organization; {account} stands for the account ID. Without them, a role ARN assumes that role |
| `--catalogue` |  | directory of catalogue files (YAML) that add to or override what the built-in catalogue says about resource types: import IDs, arguments to leave out, default skips, data sources (see https://arkwarden-io.github.io/arkwarden-import/catalogue/) |
| `--cfn-ignore` |  | with --cfn-stack: acknowledge that the stacks may be deleted without this resource, which Terraform can't import, such as a custom resource, by its logical ID, or as <stack>/<logical ID> where several stacks have it; repeat for others. It still needs Retain, as the copy of the template with Retain added gives it, so that deleting the stack never calls its handler. The CDK's Custom::S3AutoDeleteObjects and the like, which destroy what the stack's resources hold, can't be acknowledged (see https://arkwarden-io.github.io/arkwarden-import/aws/#custom-resources) |
| `--cfn-stack` |  | import the resources of this CloudFormation stack, and of the stacks nested in it, and nothing else, by name or stack ID (ARN; a deleted stack's for 90 days); repeat for other stacks. The report says whether each stack can be deleted once its resources are in Terraform, and writes a copy of its template with Retain added (see https://arkwarden-io.github.io/arkwarden-import/aws/#migrating-a-cloudformation-stack) |
| `--check` |  | check the flags and exit without listing anything: what the configuration file sets too, and the selection file, managed state sources and catalogue they name, and with --policy the policy directories, conftest, and that the policies compile (discover judges no resource) |
| `--check-public-access` |  | work out which virtual machines are open to everyone on the internet, and on which ports, for export: the answers are kept in <out>/.arkwarden-import/exposure/, with no rule and no IP address, and the log gives counts only (see https://arkwarden-io.github.io/arkwarden-import/usage/#public-access) |
| `--config` |  | configuration file, which sets flags not given on the command line and the state backend of the generated roots |
| `--default-env` |  | environment, such as dev, of the resources no --env-tags tag places, which otherwise go to {out}/envs/shared/ |
| `--engine` | `terraform` | terraform or tofu: run Terraform or OpenTofu on the roots |
| `--engine-parallelism` | `0` | how many resources Terraform or OpenTofu plans and applies at once, as its -parallelism (default 0: its own default of 10); raise it for a very large root whose provider API allows more calls, lower it to ease rate limits |
| `--engine-timeout` | `1h0m0s` | longest time one Terraform or OpenTofu command, such as the plan of one root, may run; a root whose command takes longer fails (0: no limit) |
| `--env-tags` |  | tag or label keys, such as Environment, whose value names a resource's environment: roots per environment, under {out}/envs/{env}/, for {env} in --layout (default for {env}: Environment, environment, Env, env) |
| `--external-id` |  | external ID to assume each role with, as a role's trust policy may require (sts:ExternalId); the generated roots' provider blocks assume the role with it too |
| `--fold` | `none` | none keeps every resource as its own block; for_each writes three or more resources of one type, in one file, whose blocks differ only in literal values, such as queues that have other names, as one resource with a for_each keyed by their labels, with import blocks, and moved blocks for what a root generated again has in state, following them, where the plan stays the same; what it can't prove alike stays as it is, with the reason in the report (see https://arkwarden-io.github.io/arkwarden-import/output/#folding-similar-resources) |
| `--force-unlock` |  | run even when another run holds the output directory's lock, as when that run is stuck, or when the file system can't lock; a run that is killed releases the lock by itself |
| `--format` | `text` | text, or json to also print the import report as JSON on stdout (discover: a summary of what it listed, by what manages it) |
| `--id` |  | keep only the resources of a type with these IDs, as <type>=<id>[,<id>...] such as vpc=vpc-0a1b2c3d; repeat for other types (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--ignore` |  | ignore list: the JSON document ArkWarden Cloud answers GET /api/v1/import/ignored with, naming resources not to import, whatever the selection, --with-dependencies or ownership say (see https://arkwarden-io.github.io/arkwarden-import/usage/#ignoring-resources) |
| `--imports-in-modules` |  | experimental: write the import blocks of the resources in generated local modules in each module's own imports.tf, with the import IDs its calls pass, instead of in the root's imports.tf; needs Terraform 1.16.1 or later (OpenTofu allows import blocks in the root module only), else the roots keep their import blocks, with a warning (see https://arkwarden-io.github.io/arkwarden-import/modules/#import-blocks-in-modules) |
| `--include-owned` |  | import resources whose tags or labels say another Terraform state or tool manages them (ManagedBy=Terraform, Pulumi, CloudFormation ..., aws:cloudformation:stack-name, goog-terraform-provisioned), which are left out by default |
| `--incremental` |  | add what is new to the roots earlier imports generated in --out, after the blocks of the file of its type, without changing what they have |
| `--layout` | `{out}/{provider}/{account}/{region}/` | directories of the generated roots, one root each, from {out}, {provider} (aws, azure or google), {account}, {region}, {service} and {env} (see --env-tags) |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--list-parallel` | `4` | how many services of an account and region, a subscription or a project to list at once |
| `--list-timeout` | `30m0s` | longest time to list one service in one account and region, subscription or project; a service that takes longer stops, keeps what it listed, and is reported as listed in part (0: no limit) |
| `--managed-state` |  | leave out what Terraform already manages, according to this state: state files, directories of them, or s3://bucket/prefix[?region=...&profile=...] (read with --profile unless it names one) gs://bucket/prefix or https://<account>.blob.core.windows.net/<container>/prefix (all their .tfstate objects), or tfc://<organization>/<workspace> (<prefix>* for several, ?host= for Terraform Enterprise); backend reads the configured S3, GCS or azurerm backend's state |
| `--match` |  | directory of an existing Terraform repository for the roots to match, read from its .tf files alone, locally (never its .tfvars or state): the Terraform and provider versions its roots require, main.tf or a file for each resource type, this or main for the only resource of a type, and, with --modules latest-untested, the versions of the registry modules it calls that --modules would call too (an untested version isn't called otherwise); what it doesn't settle, or what the verification gate's standards don't allow, stays as it is, and the report says which (import only; see https://arkwarden-io.github.io/arkwarden-import/usage/#matching-an-existing-repository) |
| `--merge-environments` | `true` | with environments: in the configuration file, merge the roots each stack (provider, region and {service}) has in its environments into one root they share, with what differs in vars/<env>/, where every environment's plan of it stays the same; false keeps a root per environment (see https://arkwarden-io.github.io/arkwarden-import/configuration/#environments) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--modules` | `registry` | registry moves clusters of resources into curated public modules (terraform-aws-modules, Azure Verified Modules and terraform-google-modules), at the release each adapter is tested with, where the plan stays the same, else into generated local modules; latest-untested calls each module's newest release instead; local uses generated local modules only; none keeps every resource in the root |
| `--organization` |  | import every active account of the organization (needs organizations:ListAccounts), each through the role --assume-role names |
| `-o`, `--out` | `infrastructure` | directory to write the generated roots and the report to |
| `--owner-keys` |  | tag or label keys, tried in order, whose value says who owns a resource, for the report's owner and the selection file's owner rules; read from the tags the listing returned, with no request of their own (default: owner, Owner, team, Team; labels on Google Cloud are lowercase) |
| `--parallel` | `1` | how many accounts of --accounts or --organization and regions of --regions to import at once, in all; each runs its own Terraform, so memory use grows with it |
| `--policy` |  | directory of your own OPA policies (Rego) that conftest checks with: the generated roots in the verification gate (G5), where findings are listed and never fail the check, as the roots mirror the cloud, which rules in package inventory are not run on; and, with --selection, each entry of the selection file the rules in package inventory judge, before anything is read from the cloud (findings are advice unless --policy-fail-on says otherwise); repeat or comma-separate for several. Needs conftest on PATH (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import and https://arkwarden-io.github.io/arkwarden-import/output/#your-own-policies) |
| `--policy-fail-on` | `never` | with --selection and --policy, stop before anything is generated, and for a finding on the entries of the file before anything is read from the cloud, with exit code 6, when a selected resource has a finding of the --policy rules in package inventory at this level or above: failure (a deny rule), warning (a warn rule too) or never, which lists the findings and goes on; a resource the policies say nothing of, such as one whose tags weren't read, never stops it unless --policy-fail-on-unjudged is set (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import) |
| `--policy-fail-on-unjudged` |  | with --selection and --policy, stop before anything is generated, and for a finding on the entries of the file before anything is read from the cloud, with exit code 6, when a selected resource's tags weren't read, so that rules on tags couldn't judge it (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import) |
| `--policy-preview` |  | experimental: with --selection and --policy, generate the configuration in a scratch directory under <out>/.arkwarden-import instead of in --out, run the policies on it, and write what they find onto the entries of the selection file, with stage generated, so that resources can be left out before anything is written to --out; the same command without --policy-preview and with --resume then reuses the generated roots (see https://arkwarden-io.github.io/arkwarden-import/usage/#preview-the-generated-configuration) |
| `--policy-style` | `jsonencode` | how the generated roots write IAM policy documents, such as a role's assume_role_policy and a bucket policy: jsonencode keeps the jsonencode({...}) call Terraform writes; document writes each as an aws_iam_policy_document data source, the argument reading its json, where the data source writes exactly the same policy, and keeps jsonencode, with the reason in the report, for one it can't (see https://arkwarden-io.github.io/arkwarden-import/aws/#policy-documents) |
| `--print-accounts` |  | print the cloud accounts, subscriptions or projects the command would read, one "<provider> <account>" a line, and list nothing |
| `--profile` | `default` | AWS profile, from the shared configuration and credentials files, whose credentials the import uses |
| `--query-types` |  | resource types for the query service to list through Terraform's own list resources (terraform query, Terraform 1.14 or later), for types no other service lists, or @catalogued for the preset of those the catalogue knows; with --services query (see https://arkwarden-io.github.io/arkwarden-import/usage/#listing-through-terraform) |
| `--rate-limit` | `20` | most requests a second to each cloud API: per API host, and for AWS and Azure per account or subscription too (0: no limit) |
| `--regenerate` |  | generate the roots earlier imports generated in --out again, from scratch, with moved blocks for resources at other addresses, and removed blocks for those that go to another root it generates; a root whose resources would go where neither can follow them, or be left out, is left as it was and reported as failed |
| `--regions` |  | regions to import, each into roots of its own, such as eu-west-1,us-east-1 (default: the region of the profile or the environment) |
| `--remove-gone` |  | with --incremental, remove from the roots the resources they have that the run found no longer in the cloud, where it listed every resource of their type and the roots aren't merged across environments: a removed block with destroy = false in moves.tf, so a plan makes state forget each without destroying anything (Terraform 1.7 or OpenTofu 1.10), and its resource and import blocks deleted; a resource another block still refers to is kept and reported |
| `--report-tags` |  | tag keys, such as owner,team, to count what was discovered, imported and managed by in the report, one table per key (discover: in its log and JSON summary) |
| `--resource-explorer` |  | don't list the services that AWS Resource Explorer's index shows have nothing in a region (needs an index and a default view; the index can miss resources created in the last hours, see https://arkwarden-io.github.io/arkwarden-import/aws/#resource-explorer) |
| `--resume` |  | skip the roots a previous run generated from the same resources and options, and generate again those it didn't finish, such as after a run that failed part way |
| `--reuse-inventory` |  | import from the resources arkwarden-import discover listed into the same --out, instead of listing them again |
| `--role-session-name` |  | session name to assume each role with, as CloudTrail shows it (default "arkwarden-import" for the listing, and Terraform's own for the generated roots' plans) |
| `--selection` |  | selection file from arkwarden-import discover, saying which resources to import (discover: the file to write, default selection.yaml) |
| `-s`, `--services` |  | services to import, such as vpc,s3, or "*" for all (arkwarden-import services <provider> lists them) |
| `--skip` |  | services to leave out of --services, such as vpc,s3 |
| `--split-threshold` | `1500` | with the default --layout, how many resources a root may have: one with more goes by service instead, in a root for each under the same directory, so that each plan of it stays cheap (0: never split; a --layout of your own is never split; see https://arkwarden-io.github.io/arkwarden-import/output/#layout) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--tag` |  | keep only the resources with this tag, as <key>[=<value>[,<value>...]] such as env=prod, where the service's lister supports it (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--terraform-path` |  | Terraform or OpenTofu binary (default: on PATH; Terraform >= 1.5 or OpenTofu >= 1.6, or else the newest release of the minor version this build is tested with, downloaded and verified) |
| `--untrusted-roots` |  | run Terraform on the roots in --out as on roots that may come from someone else, as the MCP server runs an incremental import: Terraform keeps its working files for each root in a directory of its own, ignoring the root's .terraform and any filesystem mirror, and installs only the providers compiled in, from their registries alone; the roots' providers and modules still run, so check what they use first |
| `-v`, `--verbose` |  | log more, such as the requests to the cloud's APIs |
| `--where` |  | keep only the resources whose attribute at a dotted path has one of these values, as <path>[=<value>[,<value>...]], where the service's lister supports it (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--with-dependencies` |  | also import the resources the selection leaves out that the resources it keeps refer to, as far as the listing says (the VPC of a subnet, the resource group and virtual network of an Azure subnet), and those they refer to in turn, instead of reading them through data sources; adds no request to the cloud, and leaves out what another state or tool manages, what an exclude rule or an excluded entry names and what was not listed (see https://arkwarden-io.github.io/arkwarden-import/usage/#choosing-what-to-import) |

## arkwarden-import azure

Generate Terraform configuration for the resources of Azure subscriptions

```
arkwarden-import azure
```

| Flag | Default | Description |
|---|---|---|
| `--all` |  | import everything the default selection includes, without a selection file |
| `--allow-partial` |  | keep going when some services or resources fail to import, leaving them out of the output, and exit 3 instead of 1 |
| `--azapi` |  | import what Resource Graph lists that azurerm has no resource type for as azapi_resource, through the Azure/azapi provider, instead of leaving it out |
| `--catalogue` |  | directory of catalogue files (YAML) that add to or override what the built-in catalogue says about resource types: import IDs, arguments to leave out, default skips, data sources (see https://arkwarden-io.github.io/arkwarden-import/catalogue/) |
| `--check` |  | check the flags and exit without listing anything: what the configuration file sets too, and the selection file, managed state sources and catalogue they name, and with --policy the policy directories, conftest, and that the policies compile (discover judges no resource) |
| `--check-public-access` |  | work out which virtual machines are open to everyone on the internet, and on which ports, for export: the answers are kept in <out>/.arkwarden-import/exposure/, with no rule and no IP address, and the log gives counts only (see https://arkwarden-io.github.io/arkwarden-import/usage/#public-access) |
| `--config` |  | configuration file, which sets flags not given on the command line and the state backend of the generated roots |
| `--default-env` |  | environment, such as dev, of the resources no --env-tags tag places, which otherwise go to {out}/envs/shared/ |
| `--engine` | `terraform` | terraform or tofu: run Terraform or OpenTofu on the roots |
| `--engine-parallelism` | `0` | how many resources Terraform or OpenTofu plans and applies at once, as its -parallelism (default 0: its own default of 10); raise it for a very large root whose provider API allows more calls, lower it to ease rate limits |
| `--engine-timeout` | `1h0m0s` | longest time one Terraform or OpenTofu command, such as the plan of one root, may run; a root whose command takes longer fails (0: no limit) |
| `--env-tags` |  | tag or label keys, such as Environment, whose value names a resource's environment: roots per environment, under {out}/envs/{env}/, for {env} in --layout (default for {env}: Environment, environment, Env, env) |
| `--fold` | `none` | none keeps every resource as its own block; for_each writes three or more resources of one type, in one file, whose blocks differ only in literal values, such as queues that have other names, as one resource with a for_each keyed by their labels, with import blocks, and moved blocks for what a root generated again has in state, following them, where the plan stays the same; what it can't prove alike stays as it is, with the reason in the report (see https://arkwarden-io.github.io/arkwarden-import/output/#folding-similar-resources) |
| `--force-unlock` |  | run even when another run holds the output directory's lock, as when that run is stuck, or when the file system can't lock; a run that is killed releases the lock by itself |
| `--format` | `text` | text, or json to also print the import report as JSON on stdout (discover: a summary of what it listed, by what manages it) |
| `--id` |  | keep only the resources of a type with these IDs, as <type>=<id>[,<id>...] such as management_lock=LOCK_ID; repeat for other types (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--ignore` |  | ignore list: the JSON document ArkWarden Cloud answers GET /api/v1/import/ignored with, naming resources not to import, whatever the selection, --with-dependencies or ownership say (see https://arkwarden-io.github.io/arkwarden-import/usage/#ignoring-resources) |
| `--imports-in-modules` |  | experimental: write the import blocks of the resources in generated local modules in each module's own imports.tf, with the import IDs its calls pass, instead of in the root's imports.tf; needs Terraform 1.16.1 or later (OpenTofu allows import blocks in the root module only), else the roots keep their import blocks, with a warning (see https://arkwarden-io.github.io/arkwarden-import/modules/#import-blocks-in-modules) |
| `--include-owned` |  | import resources whose tags or labels say another Terraform state or tool manages them (ManagedBy=Terraform, Pulumi, CloudFormation ..., aws:cloudformation:stack-name, goog-terraform-provisioned), which are left out by default |
| `--incremental` |  | add what is new to the roots earlier imports generated in --out, after the blocks of the file of its type, without changing what they have |
| `--layout` | `{out}/{provider}/{account}/{region}/` | directories of the generated roots, one root each, from {out}, {provider} (aws, azure or google), {account}, {region}, {service} and {env} (see --env-tags) |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--list-parallel` | `4` | how many services of an account and region, a subscription or a project to list at once |
| `--list-timeout` | `30m0s` | longest time to list one service in one account and region, subscription or project; a service that takes longer stops, keeps what it listed, and is reported as listed in part (0: no limit) |
| `--managed-state` |  | leave out what Terraform already manages, according to this state: state files, directories of them, or s3://bucket/prefix[?region=...&profile=...] (read with --profile unless it names one) gs://bucket/prefix or https://<account>.blob.core.windows.net/<container>/prefix (all their .tfstate objects), or tfc://<organization>/<workspace> (<prefix>* for several, ?host= for Terraform Enterprise); backend reads the configured S3, GCS or azurerm backend's state |
| `--management-group` |  | import every enabled subscription under this management group ID, in its child groups too (needs Reader on the group) |
| `--match` |  | directory of an existing Terraform repository for the roots to match, read from its .tf files alone, locally (never its .tfvars or state): the Terraform and provider versions its roots require, main.tf or a file for each resource type, this or main for the only resource of a type, and, with --modules latest-untested, the versions of the registry modules it calls that --modules would call too (an untested version isn't called otherwise); what it doesn't settle, or what the verification gate's standards don't allow, stays as it is, and the report says which (import only; see https://arkwarden-io.github.io/arkwarden-import/usage/#matching-an-existing-repository) |
| `--merge-environments` | `true` | with environments: in the configuration file, merge the roots each stack (provider, region and {service}) has in its environments into one root they share, with what differs in vars/<env>/, where every environment's plan of it stays the same; false keeps a root per environment (see https://arkwarden-io.github.io/arkwarden-import/configuration/#environments) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--modules` | `registry` | registry moves clusters of resources into curated public modules (terraform-aws-modules, Azure Verified Modules and terraform-google-modules), at the release each adapter is tested with, where the plan stays the same, else into generated local modules; latest-untested calls each module's newest release instead; local uses generated local modules only; none keeps every resource in the root |
| `-o`, `--out` | `infrastructure` | directory to write the generated roots and the report to |
| `--owner-keys` |  | tag or label keys, tried in order, whose value says who owns a resource, for the report's owner and the selection file's owner rules; read from the tags the listing returned, with no request of their own (default: owner, Owner, team, Team; labels on Google Cloud are lowercase) |
| `--parallel` | `1` | how many subscriptions of --subscriptions or --management-group to import at once, in all; each runs its own Terraform, so memory use grows with it |
| `--policy` |  | directory of your own OPA policies (Rego) that conftest checks with: the generated roots in the verification gate (G5), where findings are listed and never fail the check, as the roots mirror the cloud, which rules in package inventory are not run on; and, with --selection, each entry of the selection file the rules in package inventory judge, before anything is read from the cloud (findings are advice unless --policy-fail-on says otherwise); repeat or comma-separate for several. Needs conftest on PATH (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import and https://arkwarden-io.github.io/arkwarden-import/output/#your-own-policies) |
| `--policy-fail-on` | `never` | with --selection and --policy, stop before anything is generated, and for a finding on the entries of the file before anything is read from the cloud, with exit code 6, when a selected resource has a finding of the --policy rules in package inventory at this level or above: failure (a deny rule), warning (a warn rule too) or never, which lists the findings and goes on; a resource the policies say nothing of, such as one whose tags weren't read, never stops it unless --policy-fail-on-unjudged is set (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import) |
| `--policy-fail-on-unjudged` |  | with --selection and --policy, stop before anything is generated, and for a finding on the entries of the file before anything is read from the cloud, with exit code 6, when a selected resource's tags weren't read, so that rules on tags couldn't judge it (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import) |
| `--policy-preview` |  | experimental: with --selection and --policy, generate the configuration in a scratch directory under <out>/.arkwarden-import instead of in --out, run the policies on it, and write what they find onto the entries of the selection file, with stage generated, so that resources can be left out before anything is written to --out; the same command without --policy-preview and with --resume then reuses the generated roots (see https://arkwarden-io.github.io/arkwarden-import/usage/#preview-the-generated-configuration) |
| `--print-accounts` |  | print the cloud accounts, subscriptions or projects the command would read, one "<provider> <account>" a line, and list nothing |
| `--query-types` |  | resource types for the query service to list through Terraform's own list resources (terraform query, Terraform 1.14 or later), for types no other service lists, or @catalogued for the preset of those the catalogue knows; with --services query (see https://arkwarden-io.github.io/arkwarden-import/usage/#listing-through-terraform) |
| `--rate-limit` | `20` | most requests a second to each cloud API: per API host, and for AWS and Azure per account or subscription too (0: no limit) |
| `--regenerate` |  | generate the roots earlier imports generated in --out again, from scratch, with moved blocks for resources at other addresses, and removed blocks for those that go to another root it generates; a root whose resources would go where neither can follow them, or be left out, is left as it was and reported as failed |
| `--remove-gone` |  | with --incremental, remove from the roots the resources they have that the run found no longer in the cloud, where it listed every resource of their type and the roots aren't merged across environments: a removed block with destroy = false in moves.tf, so a plan makes state forget each without destroying anything (Terraform 1.7 or OpenTofu 1.10), and its resource and import blocks deleted; a resource another block still refers to is kept and reported |
| `--report-tags` |  | tag keys, such as owner,team, to count what was discovered, imported and managed by in the report, one table per key (discover: in its log and JSON summary) |
| `-g`, `--resource-group` |  | resource groups to import, each into roots of its own, such as web,data (default: the whole subscription) |
| `--resume` |  | skip the roots a previous run generated from the same resources and options, and generate again those it didn't finish, such as after a run that failed part way |
| `--reuse-inventory` |  | import from the resources arkwarden-import discover listed into the same --out, instead of listing them again |
| `--selection` |  | selection file from arkwarden-import discover, saying which resources to import (discover: the file to write, default selection.yaml) |
| `-s`, `--services` |  | services to import, such as resource_graph,management_lock, or "*" for all (arkwarden-import services <provider> lists them) |
| `--skip` |  | services to leave out of --services, such as resource_graph,management_lock |
| `--split-threshold` | `1500` | with the default --layout, how many resources a root may have: one with more goes by service instead, in a root for each under the same directory, so that each plan of it stays cheap (0: never split; a --layout of your own is never split; see https://arkwarden-io.github.io/arkwarden-import/output/#layout) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--subscriptions` |  | subscription IDs to import, each into roots of its own (default ARM_SUBSCRIPTION_ID) |
| `--tag` |  | keep only the resources with this tag, as <key>[=<value>[,<value>...]] such as env=prod, where the service's lister supports it (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--terraform-path` |  | Terraform or OpenTofu binary (default: on PATH; Terraform >= 1.5 or OpenTofu >= 1.6, or else the newest release of the minor version this build is tested with, downloaded and verified) |
| `--untrusted-roots` |  | run Terraform on the roots in --out as on roots that may come from someone else, as the MCP server runs an incremental import: Terraform keeps its working files for each root in a directory of its own, ignoring the root's .terraform and any filesystem mirror, and installs only the providers compiled in, from their registries alone; the roots' providers and modules still run, so check what they use first |
| `-v`, `--verbose` |  | log more, such as the requests to the cloud's APIs |
| `--where` |  | keep only the resources whose attribute at a dotted path has one of these values, as <path>[=<value>[,<value>...]], where the service's lister supports it (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--with-dependencies` |  | also import the resources the selection leaves out that the resources it keeps refer to, as far as the listing says (the VPC of a subnet, the resource group and virtual network of an Azure subnet), and those they refer to in turn, instead of reading them through data sources; adds no request to the cloud, and leaves out what another state or tool manages, what an exclude rule or an excluded entry names and what was not listed (see https://arkwarden-io.github.io/arkwarden-import/usage/#choosing-what-to-import) |

## arkwarden-import bootstrap

Write a root that creates the state backend named in the configuration file

```
arkwarden-import bootstrap [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--config` |  | configuration file with the backend (required) |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `-o`, `--out` | `infrastructure` | directory to write the bootstrap root under |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |

## arkwarden-import cfn

Translate CloudFormation templates into Terraform

```
arkwarden-import cfn
```

| Flag | Default | Description |
|---|---|---|
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |

## arkwarden-import cfn convert

Translate a CloudFormation template into Terraform files

```
arkwarden-import cfn convert <template> [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--allow-partial` |  | exit 3 rather than 1 when something couldn't be converted |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `-o`, `--out` | `cfn-terraform` | directory to write the Terraform files into; files of the same names must not exist |
| `--prevent-destroy` |  | add lifecycle prevent_destroy to resources whose DeletionPolicy is Retain |
| `--stack-name` |  | default of the stack_name variable that stands in for AWS::StackName |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |

## arkwarden-import discover

List resources into a selection file to review before importing

```
arkwarden-import discover
```

| Flag | Default | Description |
|---|---|---|
| `--config` |  | configuration file, which sets flags not given on the command line |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--pick` | `true` | open the picker on the selection file once it is written, when run in a terminal (see arkwarden-import pick) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |

## arkwarden-import discover aws

List aws resources into a selection file

```
arkwarden-import discover aws
```

| Flag | Default | Description |
|---|---|---|
| `--accounts` |  | accounts to import, each through the role --assume-role names |
| `--all` |  | import everything the default selection includes, without a selection file |
| `--allow-partial` |  | keep going when some services or resources fail to import, leaving them out of the output, and exit 3 instead of 1 |
| `--app` |  | scope the selection file to an application: include this seed and everything it refers to, directly or through each other, as far as the listing says, and leave the rest out; a seed is a resource's import ID or ARN, or tag:<key>=<value> (tag:<key> for any value) for every resource with the tag; repeat for more seeds, and list the services the application uses; adds no request to the cloud, and fails if a seed names no listed resource (see https://arkwarden-io.github.io/arkwarden-import/usage/#choosing-what-to-import) |
| `--app-dependents` |  | with --app, include the resources that refer to the seeds too, and those that refer to them in turn, such as the listeners of a load balancer |
| `--assume-role` | `arn:aws:iam::{account}:role/arkwarden-import-readonly` | role to assume in each account of --accounts or --organization; {account} stands for the account ID. Without them, a role ARN assumes that role |
| `--catalogue` |  | directory of catalogue files (YAML) that add to or override what the built-in catalogue says about resource types: import IDs, arguments to leave out, default skips, data sources (see https://arkwarden-io.github.io/arkwarden-import/catalogue/) |
| `--cfn-ignore` |  | with --cfn-stack: acknowledge that the stacks may be deleted without this resource, which Terraform can't import, such as a custom resource, by its logical ID, or as <stack>/<logical ID> where several stacks have it; repeat for others. It still needs Retain, as the copy of the template with Retain added gives it, so that deleting the stack never calls its handler. The CDK's Custom::S3AutoDeleteObjects and the like, which destroy what the stack's resources hold, can't be acknowledged (see https://arkwarden-io.github.io/arkwarden-import/aws/#custom-resources) |
| `--cfn-stack` |  | import the resources of this CloudFormation stack, and of the stacks nested in it, and nothing else, by name or stack ID (ARN; a deleted stack's for 90 days); repeat for other stacks. The report says whether each stack can be deleted once its resources are in Terraform, and writes a copy of its template with Retain added (see https://arkwarden-io.github.io/arkwarden-import/aws/#migrating-a-cloudformation-stack) |
| `--check` |  | check the flags and exit without listing anything: what the configuration file sets too, and the selection file, managed state sources and catalogue they name, and with --policy the policy directories, conftest, and that the policies compile (discover judges no resource) |
| `--check-public-access` |  | work out which virtual machines are open to everyone on the internet, and on which ports, for export: the answers are kept in <out>/.arkwarden-import/exposure/, with no rule and no IP address, and the log gives counts only (see https://arkwarden-io.github.io/arkwarden-import/usage/#public-access) |
| `--config` |  | configuration file, which sets flags not given on the command line |
| `--default-env` |  | environment, such as dev, of the resources no --env-tags tag places, which otherwise go to {out}/envs/shared/ |
| `--engine` | `terraform` | terraform or tofu: run Terraform or OpenTofu on the roots |
| `--engine-parallelism` | `0` | how many resources Terraform or OpenTofu plans and applies at once, as its -parallelism (default 0: its own default of 10); raise it for a very large root whose provider API allows more calls, lower it to ease rate limits |
| `--engine-timeout` | `1h0m0s` | longest time one Terraform or OpenTofu command, such as the plan of one root, may run; a root whose command takes longer fails (0: no limit) |
| `--env-tags` |  | tag or label keys, such as Environment, whose value names a resource's environment: roots per environment, under {out}/envs/{env}/, for {env} in --layout (default for {env}: Environment, environment, Env, env) |
| `--external-id` |  | external ID to assume each role with, as a role's trust policy may require (sts:ExternalId); the generated roots' provider blocks assume the role with it too |
| `--fold` | `none` | none keeps every resource as its own block; for_each writes three or more resources of one type, in one file, whose blocks differ only in literal values, such as queues that have other names, as one resource with a for_each keyed by their labels, with import blocks, and moved blocks for what a root generated again has in state, following them, where the plan stays the same; what it can't prove alike stays as it is, with the reason in the report (see https://arkwarden-io.github.io/arkwarden-import/output/#folding-similar-resources) |
| `--force-unlock` |  | run even when another run holds the output directory's lock, as when that run is stuck, or when the file system can't lock; a run that is killed releases the lock by itself |
| `--format` | `text` | text, or json to also print the import report as JSON on stdout (discover: a summary of what it listed, by what manages it) |
| `--id` |  | keep only the resources of a type with these IDs, as <type>=<id>[,<id>...] such as vpc=vpc-0a1b2c3d; repeat for other types (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--ignore` |  | ignore list: the JSON document ArkWarden Cloud answers GET /api/v1/import/ignored with, naming resources not to import, whatever the selection, --with-dependencies or ownership say (see https://arkwarden-io.github.io/arkwarden-import/usage/#ignoring-resources) |
| `--imports-in-modules` |  | experimental: write the import blocks of the resources in generated local modules in each module's own imports.tf, with the import IDs its calls pass, instead of in the root's imports.tf; needs Terraform 1.16.1 or later (OpenTofu allows import blocks in the root module only), else the roots keep their import blocks, with a warning (see https://arkwarden-io.github.io/arkwarden-import/modules/#import-blocks-in-modules) |
| `--include-owned` |  | import resources whose tags or labels say another Terraform state or tool manages them (ManagedBy=Terraform, Pulumi, CloudFormation ..., aws:cloudformation:stack-name, goog-terraform-provisioned), which are left out by default |
| `--incremental` |  | add what is new to the roots earlier imports generated in --out, after the blocks of the file of its type, without changing what they have |
| `--layout` | `{out}/{provider}/{account}/{region}/` | directories of the generated roots, one root each, from {out}, {provider} (aws, azure or google), {account}, {region}, {service} and {env} (see --env-tags) |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--list-parallel` | `4` | how many services of an account and region, a subscription or a project to list at once |
| `--list-timeout` | `30m0s` | longest time to list one service in one account and region, subscription or project; a service that takes longer stops, keeps what it listed, and is reported as listed in part (0: no limit) |
| `--managed-state` |  | leave out what Terraform already manages, according to this state: state files, directories of them, or s3://bucket/prefix[?region=...&profile=...] (read with --profile unless it names one) gs://bucket/prefix or https://<account>.blob.core.windows.net/<container>/prefix (all their .tfstate objects), or tfc://<organization>/<workspace> (<prefix>* for several, ?host= for Terraform Enterprise); backend reads the configured S3, GCS or azurerm backend's state |
| `--match` |  | directory of an existing Terraform repository for the roots to match, read from its .tf files alone, locally (never its .tfvars or state): the Terraform and provider versions its roots require, main.tf or a file for each resource type, this or main for the only resource of a type, and, with --modules latest-untested, the versions of the registry modules it calls that --modules would call too (an untested version isn't called otherwise); what it doesn't settle, or what the verification gate's standards don't allow, stays as it is, and the report says which (import only; see https://arkwarden-io.github.io/arkwarden-import/usage/#matching-an-existing-repository) |
| `--merge-environments` | `true` | with environments: in the configuration file, merge the roots each stack (provider, region and {service}) has in its environments into one root they share, with what differs in vars/<env>/, where every environment's plan of it stays the same; false keeps a root per environment (see https://arkwarden-io.github.io/arkwarden-import/configuration/#environments) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--modules` | `registry` | registry moves clusters of resources into curated public modules (terraform-aws-modules, Azure Verified Modules and terraform-google-modules), at the release each adapter is tested with, where the plan stays the same, else into generated local modules; latest-untested calls each module's newest release instead; local uses generated local modules only; none keeps every resource in the root |
| `--organization` |  | import every active account of the organization (needs organizations:ListAccounts), each through the role --assume-role names |
| `-o`, `--out` | `infrastructure` | directory to write the generated roots and the report to |
| `--owner-keys` |  | tag or label keys, tried in order, whose value says who owns a resource, for the report's owner and the selection file's owner rules; read from the tags the listing returned, with no request of their own (default: owner, Owner, team, Team; labels on Google Cloud are lowercase) |
| `--parallel` | `1` | how many accounts of --accounts or --organization and regions of --regions to import at once, in all; each runs its own Terraform, so memory use grows with it |
| `--pick` | `true` | open the picker on the selection file once it is written, when run in a terminal (see arkwarden-import pick) |
| `--policy` |  | directory of your own OPA policies (Rego, package inventory) that conftest judges each entry of the selection file with, once it is written: the findings go on the entries as a policy list, with a digest of the policies and of conftest and OPA in the file's header, and are advice, never changing include (unless --policy-exclude says so) or the exit code; repeat or comma-separate for several. Needs conftest on PATH (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import) |
| `--policy-exclude` |  | with --policy, failure leaves out of the selection file the resources that break a deny rule: include: false, with the rule in the entry's reason, which later runs keep; off by default, as findings are advice (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import) |
| `--policy-style` | `jsonencode` | how the generated roots write IAM policy documents, such as a role's assume_role_policy and a bucket policy: jsonencode keeps the jsonencode({...}) call Terraform writes; document writes each as an aws_iam_policy_document data source, the argument reading its json, where the data source writes exactly the same policy, and keeps jsonencode, with the reason in the report, for one it can't (see https://arkwarden-io.github.io/arkwarden-import/aws/#policy-documents) |
| `--print-accounts` |  | print the cloud accounts, subscriptions or projects the command would read, one "<provider> <account>" a line, and list nothing |
| `--profile` | `default` | AWS profile, from the shared configuration and credentials files, whose credentials the import uses |
| `--query-types` |  | resource types for the query service to list through Terraform's own list resources (terraform query, Terraform 1.14 or later), for types no other service lists, or @catalogued for the preset of those the catalogue knows; with --services query (see https://arkwarden-io.github.io/arkwarden-import/usage/#listing-through-terraform) |
| `--rate-limit` | `20` | most requests a second to each cloud API: per API host, and for AWS and Azure per account or subscription too (0: no limit) |
| `--regenerate` |  | generate the roots earlier imports generated in --out again, from scratch, with moved blocks for resources at other addresses, and removed blocks for those that go to another root it generates; a root whose resources would go where neither can follow them, or be left out, is left as it was and reported as failed |
| `--regions` |  | regions to import, each into roots of its own, such as eu-west-1,us-east-1 (default: the region of the profile or the environment) |
| `--remove-gone` |  | with --incremental, remove from the roots the resources they have that the run found no longer in the cloud, where it listed every resource of their type and the roots aren't merged across environments: a removed block with destroy = false in moves.tf, so a plan makes state forget each without destroying anything (Terraform 1.7 or OpenTofu 1.10), and its resource and import blocks deleted; a resource another block still refers to is kept and reported |
| `--report` |  | after the selection file is written, print the estate ranking of what nothing manages, as arkwarden-import estate does (Markdown; with --format json, under the estate key of the summary); reads the selection file and the saved inventories and makes no request to the cloud (see https://arkwarden-io.github.io/arkwarden-import/estate/) |
| `--report-tags` |  | tag keys, such as owner,team, to count what was discovered, imported and managed by in the report, one table per key (discover: in its log and JSON summary) |
| `--resource-explorer` |  | don't list the services that AWS Resource Explorer's index shows have nothing in a region (needs an index and a default view; the index can miss resources created in the last hours, see https://arkwarden-io.github.io/arkwarden-import/aws/#resource-explorer) |
| `--resume` |  | skip the roots a previous run generated from the same resources and options, and generate again those it didn't finish, such as after a run that failed part way |
| `--reuse-inventory` |  | import from the resources arkwarden-import discover listed into the same --out, instead of listing them again |
| `--role-session-name` |  | session name to assume each role with, as CloudTrail shows it (default "arkwarden-import" for the listing, and Terraform's own for the generated roots' plans) |
| `--selection` |  | selection file from arkwarden-import discover, saying which resources to import (discover: the file to write, default selection.yaml) |
| `-s`, `--services` |  | services to import, such as vpc,s3, or "*" for all (arkwarden-import services <provider> lists them) |
| `--skip` |  | services to leave out of --services, such as vpc,s3 |
| `--split-threshold` | `1500` | with the default --layout, how many resources a root may have: one with more goes by service instead, in a root for each under the same directory, so that each plan of it stays cheap (0: never split; a --layout of your own is never split; see https://arkwarden-io.github.io/arkwarden-import/output/#layout) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--tag` |  | keep only the resources with this tag, as <key>[=<value>[,<value>...]] such as env=prod, where the service's lister supports it (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--terraform-path` |  | Terraform or OpenTofu binary (default: on PATH; Terraform >= 1.5 or OpenTofu >= 1.6, or else the newest release of the minor version this build is tested with, downloaded and verified) |
| `--untrusted-roots` |  | run Terraform on the roots in --out as on roots that may come from someone else, as the MCP server runs an incremental import: Terraform keeps its working files for each root in a directory of its own, ignoring the root's .terraform and any filesystem mirror, and installs only the providers compiled in, from their registries alone; the roots' providers and modules still run, so check what they use first |
| `-v`, `--verbose` |  | log more, such as the requests to the cloud's APIs |
| `--where` |  | keep only the resources whose attribute at a dotted path has one of these values, as <path>[=<value>[,<value>...]], where the service's lister supports it (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--with-dependencies` |  | also import the resources the selection leaves out that the resources it keeps refer to, as far as the listing says (the VPC of a subnet, the resource group and virtual network of an Azure subnet), and those they refer to in turn, instead of reading them through data sources; adds no request to the cloud, and leaves out what another state or tool manages, what an exclude rule or an excluded entry names and what was not listed (see https://arkwarden-io.github.io/arkwarden-import/usage/#choosing-what-to-import) |

## arkwarden-import discover azure

List azure resources into a selection file

```
arkwarden-import discover azure
```

| Flag | Default | Description |
|---|---|---|
| `--all` |  | import everything the default selection includes, without a selection file |
| `--allow-partial` |  | keep going when some services or resources fail to import, leaving them out of the output, and exit 3 instead of 1 |
| `--app` |  | scope the selection file to an application: include this seed and everything it refers to, directly or through each other, as far as the listing says, and leave the rest out; a seed is a resource's import ID or ARN, or tag:<key>=<value> (tag:<key> for any value) for every resource with the tag; repeat for more seeds, and list the services the application uses; adds no request to the cloud, and fails if a seed names no listed resource (see https://arkwarden-io.github.io/arkwarden-import/usage/#choosing-what-to-import) |
| `--app-dependents` |  | with --app, include the resources that refer to the seeds too, and those that refer to them in turn, such as the listeners of a load balancer |
| `--azapi` |  | import what Resource Graph lists that azurerm has no resource type for as azapi_resource, through the Azure/azapi provider, instead of leaving it out |
| `--catalogue` |  | directory of catalogue files (YAML) that add to or override what the built-in catalogue says about resource types: import IDs, arguments to leave out, default skips, data sources (see https://arkwarden-io.github.io/arkwarden-import/catalogue/) |
| `--check` |  | check the flags and exit without listing anything: what the configuration file sets too, and the selection file, managed state sources and catalogue they name, and with --policy the policy directories, conftest, and that the policies compile (discover judges no resource) |
| `--check-public-access` |  | work out which virtual machines are open to everyone on the internet, and on which ports, for export: the answers are kept in <out>/.arkwarden-import/exposure/, with no rule and no IP address, and the log gives counts only (see https://arkwarden-io.github.io/arkwarden-import/usage/#public-access) |
| `--config` |  | configuration file, which sets flags not given on the command line |
| `--default-env` |  | environment, such as dev, of the resources no --env-tags tag places, which otherwise go to {out}/envs/shared/ |
| `--engine` | `terraform` | terraform or tofu: run Terraform or OpenTofu on the roots |
| `--engine-parallelism` | `0` | how many resources Terraform or OpenTofu plans and applies at once, as its -parallelism (default 0: its own default of 10); raise it for a very large root whose provider API allows more calls, lower it to ease rate limits |
| `--engine-timeout` | `1h0m0s` | longest time one Terraform or OpenTofu command, such as the plan of one root, may run; a root whose command takes longer fails (0: no limit) |
| `--env-tags` |  | tag or label keys, such as Environment, whose value names a resource's environment: roots per environment, under {out}/envs/{env}/, for {env} in --layout (default for {env}: Environment, environment, Env, env) |
| `--fold` | `none` | none keeps every resource as its own block; for_each writes three or more resources of one type, in one file, whose blocks differ only in literal values, such as queues that have other names, as one resource with a for_each keyed by their labels, with import blocks, and moved blocks for what a root generated again has in state, following them, where the plan stays the same; what it can't prove alike stays as it is, with the reason in the report (see https://arkwarden-io.github.io/arkwarden-import/output/#folding-similar-resources) |
| `--force-unlock` |  | run even when another run holds the output directory's lock, as when that run is stuck, or when the file system can't lock; a run that is killed releases the lock by itself |
| `--format` | `text` | text, or json to also print the import report as JSON on stdout (discover: a summary of what it listed, by what manages it) |
| `--id` |  | keep only the resources of a type with these IDs, as <type>=<id>[,<id>...] such as management_lock=LOCK_ID; repeat for other types (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--ignore` |  | ignore list: the JSON document ArkWarden Cloud answers GET /api/v1/import/ignored with, naming resources not to import, whatever the selection, --with-dependencies or ownership say (see https://arkwarden-io.github.io/arkwarden-import/usage/#ignoring-resources) |
| `--imports-in-modules` |  | experimental: write the import blocks of the resources in generated local modules in each module's own imports.tf, with the import IDs its calls pass, instead of in the root's imports.tf; needs Terraform 1.16.1 or later (OpenTofu allows import blocks in the root module only), else the roots keep their import blocks, with a warning (see https://arkwarden-io.github.io/arkwarden-import/modules/#import-blocks-in-modules) |
| `--include-owned` |  | import resources whose tags or labels say another Terraform state or tool manages them (ManagedBy=Terraform, Pulumi, CloudFormation ..., aws:cloudformation:stack-name, goog-terraform-provisioned), which are left out by default |
| `--incremental` |  | add what is new to the roots earlier imports generated in --out, after the blocks of the file of its type, without changing what they have |
| `--layout` | `{out}/{provider}/{account}/{region}/` | directories of the generated roots, one root each, from {out}, {provider} (aws, azure or google), {account}, {region}, {service} and {env} (see --env-tags) |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--list-parallel` | `4` | how many services of an account and region, a subscription or a project to list at once |
| `--list-timeout` | `30m0s` | longest time to list one service in one account and region, subscription or project; a service that takes longer stops, keeps what it listed, and is reported as listed in part (0: no limit) |
| `--managed-state` |  | leave out what Terraform already manages, according to this state: state files, directories of them, or s3://bucket/prefix[?region=...&profile=...] (read with --profile unless it names one) gs://bucket/prefix or https://<account>.blob.core.windows.net/<container>/prefix (all their .tfstate objects), or tfc://<organization>/<workspace> (<prefix>* for several, ?host= for Terraform Enterprise); backend reads the configured S3, GCS or azurerm backend's state |
| `--management-group` |  | import every enabled subscription under this management group ID, in its child groups too (needs Reader on the group) |
| `--match` |  | directory of an existing Terraform repository for the roots to match, read from its .tf files alone, locally (never its .tfvars or state): the Terraform and provider versions its roots require, main.tf or a file for each resource type, this or main for the only resource of a type, and, with --modules latest-untested, the versions of the registry modules it calls that --modules would call too (an untested version isn't called otherwise); what it doesn't settle, or what the verification gate's standards don't allow, stays as it is, and the report says which (import only; see https://arkwarden-io.github.io/arkwarden-import/usage/#matching-an-existing-repository) |
| `--merge-environments` | `true` | with environments: in the configuration file, merge the roots each stack (provider, region and {service}) has in its environments into one root they share, with what differs in vars/<env>/, where every environment's plan of it stays the same; false keeps a root per environment (see https://arkwarden-io.github.io/arkwarden-import/configuration/#environments) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--modules` | `registry` | registry moves clusters of resources into curated public modules (terraform-aws-modules, Azure Verified Modules and terraform-google-modules), at the release each adapter is tested with, where the plan stays the same, else into generated local modules; latest-untested calls each module's newest release instead; local uses generated local modules only; none keeps every resource in the root |
| `-o`, `--out` | `infrastructure` | directory to write the generated roots and the report to |
| `--owner-keys` |  | tag or label keys, tried in order, whose value says who owns a resource, for the report's owner and the selection file's owner rules; read from the tags the listing returned, with no request of their own (default: owner, Owner, team, Team; labels on Google Cloud are lowercase) |
| `--parallel` | `1` | how many subscriptions of --subscriptions or --management-group to import at once, in all; each runs its own Terraform, so memory use grows with it |
| `--pick` | `true` | open the picker on the selection file once it is written, when run in a terminal (see arkwarden-import pick) |
| `--policy` |  | directory of your own OPA policies (Rego, package inventory) that conftest judges each entry of the selection file with, once it is written: the findings go on the entries as a policy list, with a digest of the policies and of conftest and OPA in the file's header, and are advice, never changing include (unless --policy-exclude says so) or the exit code; repeat or comma-separate for several. Needs conftest on PATH (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import) |
| `--policy-exclude` |  | with --policy, failure leaves out of the selection file the resources that break a deny rule: include: false, with the rule in the entry's reason, which later runs keep; off by default, as findings are advice (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import) |
| `--print-accounts` |  | print the cloud accounts, subscriptions or projects the command would read, one "<provider> <account>" a line, and list nothing |
| `--query-types` |  | resource types for the query service to list through Terraform's own list resources (terraform query, Terraform 1.14 or later), for types no other service lists, or @catalogued for the preset of those the catalogue knows; with --services query (see https://arkwarden-io.github.io/arkwarden-import/usage/#listing-through-terraform) |
| `--rate-limit` | `20` | most requests a second to each cloud API: per API host, and for AWS and Azure per account or subscription too (0: no limit) |
| `--regenerate` |  | generate the roots earlier imports generated in --out again, from scratch, with moved blocks for resources at other addresses, and removed blocks for those that go to another root it generates; a root whose resources would go where neither can follow them, or be left out, is left as it was and reported as failed |
| `--remove-gone` |  | with --incremental, remove from the roots the resources they have that the run found no longer in the cloud, where it listed every resource of their type and the roots aren't merged across environments: a removed block with destroy = false in moves.tf, so a plan makes state forget each without destroying anything (Terraform 1.7 or OpenTofu 1.10), and its resource and import blocks deleted; a resource another block still refers to is kept and reported |
| `--report` |  | after the selection file is written, print the estate ranking of what nothing manages, as arkwarden-import estate does (Markdown; with --format json, under the estate key of the summary); reads the selection file and the saved inventories and makes no request to the cloud (see https://arkwarden-io.github.io/arkwarden-import/estate/) |
| `--report-tags` |  | tag keys, such as owner,team, to count what was discovered, imported and managed by in the report, one table per key (discover: in its log and JSON summary) |
| `-g`, `--resource-group` |  | resource groups to import, each into roots of its own, such as web,data (default: the whole subscription) |
| `--resume` |  | skip the roots a previous run generated from the same resources and options, and generate again those it didn't finish, such as after a run that failed part way |
| `--reuse-inventory` |  | import from the resources arkwarden-import discover listed into the same --out, instead of listing them again |
| `--selection` |  | selection file from arkwarden-import discover, saying which resources to import (discover: the file to write, default selection.yaml) |
| `-s`, `--services` |  | services to import, such as resource_graph,management_lock, or "*" for all (arkwarden-import services <provider> lists them) |
| `--skip` |  | services to leave out of --services, such as resource_graph,management_lock |
| `--split-threshold` | `1500` | with the default --layout, how many resources a root may have: one with more goes by service instead, in a root for each under the same directory, so that each plan of it stays cheap (0: never split; a --layout of your own is never split; see https://arkwarden-io.github.io/arkwarden-import/output/#layout) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--subscriptions` |  | subscription IDs to import, each into roots of its own (default ARM_SUBSCRIPTION_ID) |
| `--tag` |  | keep only the resources with this tag, as <key>[=<value>[,<value>...]] such as env=prod, where the service's lister supports it (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--terraform-path` |  | Terraform or OpenTofu binary (default: on PATH; Terraform >= 1.5 or OpenTofu >= 1.6, or else the newest release of the minor version this build is tested with, downloaded and verified) |
| `--untrusted-roots` |  | run Terraform on the roots in --out as on roots that may come from someone else, as the MCP server runs an incremental import: Terraform keeps its working files for each root in a directory of its own, ignoring the root's .terraform and any filesystem mirror, and installs only the providers compiled in, from their registries alone; the roots' providers and modules still run, so check what they use first |
| `-v`, `--verbose` |  | log more, such as the requests to the cloud's APIs |
| `--where` |  | keep only the resources whose attribute at a dotted path has one of these values, as <path>[=<value>[,<value>...]], where the service's lister supports it (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--with-dependencies` |  | also import the resources the selection leaves out that the resources it keeps refer to, as far as the listing says (the VPC of a subnet, the resource group and virtual network of an Azure subnet), and those they refer to in turn, instead of reading them through data sources; adds no request to the cloud, and leaves out what another state or tool manages, what an exclude rule or an excluded entry names and what was not listed (see https://arkwarden-io.github.io/arkwarden-import/usage/#choosing-what-to-import) |

## arkwarden-import discover google

List google resources into a selection file

```
arkwarden-import discover google
```

| Flag | Default | Description |
|---|---|---|
| `--all` |  | import everything the default selection includes, without a selection file |
| `--allow-partial` |  | keep going when some services or resources fail to import, leaving them out of the output, and exit 3 instead of 1 |
| `--app` |  | scope the selection file to an application: include this seed and everything it refers to, directly or through each other, as far as the listing says, and leave the rest out; a seed is a resource's import ID or ARN, or tag:<key>=<value> (tag:<key> for any value) for every resource with the tag; repeat for more seeds, and list the services the application uses; adds no request to the cloud, and fails if a seed names no listed resource (see https://arkwarden-io.github.io/arkwarden-import/usage/#choosing-what-to-import) |
| `--app-dependents` |  | with --app, include the resources that refer to the seeds too, and those that refer to them in turn, such as the listeners of a load balancer |
| `--beta` |  | generate configuration for the google-beta provider instead of google, for resources and arguments only it has |
| `--catalogue` |  | directory of catalogue files (YAML) that add to or override what the built-in catalogue says about resource types: import IDs, arguments to leave out, default skips, data sources (see https://arkwarden-io.github.io/arkwarden-import/catalogue/) |
| `--check` |  | check the flags and exit without listing anything: what the configuration file sets too, and the selection file, managed state sources and catalogue they name, and with --policy the policy directories, conftest, and that the policies compile (discover judges no resource) |
| `--check-public-access` |  | work out which virtual machines are open to everyone on the internet, and on which ports, for export: the answers are kept in <out>/.arkwarden-import/exposure/, with no rule and no IP address, and the log gives counts only (see https://arkwarden-io.github.io/arkwarden-import/usage/#public-access) |
| `--config` |  | configuration file, which sets flags not given on the command line |
| `--default-env` |  | environment, such as dev, of the resources no --env-tags tag places, which otherwise go to {out}/envs/shared/ |
| `--engine` | `terraform` | terraform or tofu: run Terraform or OpenTofu on the roots |
| `--engine-parallelism` | `0` | how many resources Terraform or OpenTofu plans and applies at once, as its -parallelism (default 0: its own default of 10); raise it for a very large root whose provider API allows more calls, lower it to ease rate limits |
| `--engine-timeout` | `1h0m0s` | longest time one Terraform or OpenTofu command, such as the plan of one root, may run; a root whose command takes longer fails (0: no limit) |
| `--env-tags` |  | tag or label keys, such as Environment, whose value names a resource's environment: roots per environment, under {out}/envs/{env}/, for {env} in --layout (default for {env}: Environment, environment, Env, env) |
| `--fold` | `none` | none keeps every resource as its own block; for_each writes three or more resources of one type, in one file, whose blocks differ only in literal values, such as queues that have other names, as one resource with a for_each keyed by their labels, with import blocks, and moved blocks for what a root generated again has in state, following them, where the plan stays the same; what it can't prove alike stays as it is, with the reason in the report (see https://arkwarden-io.github.io/arkwarden-import/output/#folding-similar-resources) |
| `--folders` |  | import every active project of these folder IDs, in their subfolders too |
| `--force-unlock` |  | run even when another run holds the output directory's lock, as when that run is stuck, or when the file system can't lock; a run that is killed releases the lock by itself |
| `--format` | `text` | text, or json to also print the import report as JSON on stdout (discover: a summary of what it listed, by what manages it) |
| `--id` |  | keep only the resources of a type with these IDs, as <type>=<id>[,<id>...] such as storage_bucket=my-logs; repeat for other types (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--ignore` |  | ignore list: the JSON document ArkWarden Cloud answers GET /api/v1/import/ignored with, naming resources not to import, whatever the selection, --with-dependencies or ownership say (see https://arkwarden-io.github.io/arkwarden-import/usage/#ignoring-resources) |
| `--imports-in-modules` |  | experimental: write the import blocks of the resources in generated local modules in each module's own imports.tf, with the import IDs its calls pass, instead of in the root's imports.tf; needs Terraform 1.16.1 or later (OpenTofu allows import blocks in the root module only), else the roots keep their import blocks, with a warning (see https://arkwarden-io.github.io/arkwarden-import/modules/#import-blocks-in-modules) |
| `--include-owned` |  | import resources whose tags or labels say another Terraform state or tool manages them (ManagedBy=Terraform, Pulumi, CloudFormation ..., aws:cloudformation:stack-name, goog-terraform-provisioned), which are left out by default |
| `--incremental` |  | add what is new to the roots earlier imports generated in --out, after the blocks of the file of its type, without changing what they have |
| `--layout` | `{out}/{provider}/{account}/{region}/` | directories of the generated roots, one root each, from {out}, {provider} (aws, azure or google), {account}, {region}, {service} and {env} (see --env-tags) |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--list-parallel` | `4` | how many services of an account and region, a subscription or a project to list at once |
| `--list-timeout` | `30m0s` | longest time to list one service in one account and region, subscription or project; a service that takes longer stops, keeps what it listed, and is reported as listed in part (0: no limit) |
| `--managed-state` |  | leave out what Terraform already manages, according to this state: state files, directories of them, or s3://bucket/prefix[?region=...&profile=...] (read with --profile unless it names one) gs://bucket/prefix or https://<account>.blob.core.windows.net/<container>/prefix (all their .tfstate objects), or tfc://<organization>/<workspace> (<prefix>* for several, ?host= for Terraform Enterprise); backend reads the configured S3, GCS or azurerm backend's state |
| `--match` |  | directory of an existing Terraform repository for the roots to match, read from its .tf files alone, locally (never its .tfvars or state): the Terraform and provider versions its roots require, main.tf or a file for each resource type, this or main for the only resource of a type, and, with --modules latest-untested, the versions of the registry modules it calls that --modules would call too (an untested version isn't called otherwise); what it doesn't settle, or what the verification gate's standards don't allow, stays as it is, and the report says which (import only; see https://arkwarden-io.github.io/arkwarden-import/usage/#matching-an-existing-repository) |
| `--merge-environments` | `true` | with environments: in the configuration file, merge the roots each stack (provider, region and {service}) has in its environments into one root they share, with what differs in vars/<env>/, where every environment's plan of it stays the same; false keeps a root per environment (see https://arkwarden-io.github.io/arkwarden-import/configuration/#environments) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--modules` | `registry` | registry moves clusters of resources into curated public modules (terraform-aws-modules, Azure Verified Modules and terraform-google-modules), at the release each adapter is tested with, where the plan stays the same, else into generated local modules; latest-untested calls each module's newest release instead; local uses generated local modules only; none keeps every resource in the root |
| `--organization` |  | import every active project of this organization ID, in its folders too (needs resourcemanager.projects.list and folders.list, as roles/browser grants) |
| `-o`, `--out` | `infrastructure` | directory to write the generated roots and the report to |
| `--owner-keys` |  | tag or label keys, tried in order, whose value says who owns a resource, for the report's owner and the selection file's owner rules; read from the tags the listing returned, with no request of their own (default: owner, Owner, team, Team; labels on Google Cloud are lowercase) |
| `--parallel` | `1` | how many projects of --projects, --organization or --folders and regions of --regions to import at once, in all; each runs its own Terraform, so memory use grows with it |
| `--pick` | `true` | open the picker on the selection file once it is written, when run in a terminal (see arkwarden-import pick) |
| `--policy` |  | directory of your own OPA policies (Rego, package inventory) that conftest judges each entry of the selection file with, once it is written: the findings go on the entries as a policy list, with a digest of the policies and of conftest and OPA in the file's header, and are advice, never changing include (unless --policy-exclude says so) or the exit code; repeat or comma-separate for several. Needs conftest on PATH (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import) |
| `--policy-exclude` |  | with --policy, failure leaves out of the selection file the resources that break a deny rule: include: false, with the rule in the entry's reason, which later runs keep; off by default, as findings are advice (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import) |
| `--print-accounts` |  | print the cloud accounts, subscriptions or projects the command would read, one "<provider> <account>" a line, and list nothing |
| `--projects` |  | projects to import |
| `--query-types` |  | resource types for the query service to list through Terraform's own list resources (terraform query, Terraform 1.14 or later), for types no other service lists, or @catalogued for the preset of those the catalogue knows; with --services query (see https://arkwarden-io.github.io/arkwarden-import/usage/#listing-through-terraform) |
| `--rate-limit` | `20` | most requests a second to each cloud API: per API host, and for AWS and Azure per account or subscription too (0: no limit) |
| `--regenerate` |  | generate the roots earlier imports generated in --out again, from scratch, with moved blocks for resources at other addresses, and removed blocks for those that go to another root it generates; a root whose resources would go where neither can follow them, or be left out, is left as it was and reported as failed |
| `--regions` | `[global]` | regions to import, each into roots of its own, such as global,europe-west1; global holds the resources that belong to no region |
| `--remove-gone` |  | with --incremental, remove from the roots the resources they have that the run found no longer in the cloud, where it listed every resource of their type and the roots aren't merged across environments: a removed block with destroy = false in moves.tf, so a plan makes state forget each without destroying anything (Terraform 1.7 or OpenTofu 1.10), and its resource and import blocks deleted; a resource another block still refers to is kept and reported |
| `--report` |  | after the selection file is written, print the estate ranking of what nothing manages, as arkwarden-import estate does (Markdown; with --format json, under the estate key of the summary); reads the selection file and the saved inventories and makes no request to the cloud (see https://arkwarden-io.github.io/arkwarden-import/estate/) |
| `--report-tags` |  | tag keys, such as owner,team, to count what was discovered, imported and managed by in the report, one table per key (discover: in its log and JSON summary) |
| `--resume` |  | skip the roots a previous run generated from the same resources and options, and generate again those it didn't finish, such as after a run that failed part way |
| `--reuse-inventory` |  | import from the resources arkwarden-import discover listed into the same --out, instead of listing them again |
| `--selection` |  | selection file from arkwarden-import discover, saying which resources to import (discover: the file to write, default selection.yaml) |
| `-s`, `--services` |  | services to import, such as cloud_asset,iam, or "*" for all (arkwarden-import services <provider> lists them) |
| `--skip` |  | services to leave out of --services, such as cloud_asset,iam |
| `--split-threshold` | `1500` | with the default --layout, how many resources a root may have: one with more goes by service instead, in a root for each under the same directory, so that each plan of it stays cheap (0: never split; a --layout of your own is never split; see https://arkwarden-io.github.io/arkwarden-import/output/#layout) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--tag` |  | keep only the resources with this tag, as <key>[=<value>[,<value>...]] such as env=prod, where the service's lister supports it (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--terraform-path` |  | Terraform or OpenTofu binary (default: on PATH; Terraform >= 1.5 or OpenTofu >= 1.6, or else the newest release of the minor version this build is tested with, downloaded and verified) |
| `--untrusted-roots` |  | run Terraform on the roots in --out as on roots that may come from someone else, as the MCP server runs an incremental import: Terraform keeps its working files for each root in a directory of its own, ignoring the root's .terraform and any filesystem mirror, and installs only the providers compiled in, from their registries alone; the roots' providers and modules still run, so check what they use first |
| `-v`, `--verbose` |  | log more, such as the requests to the cloud's APIs |
| `--where` |  | keep only the resources whose attribute at a dotted path has one of these values, as <path>[=<value>[,<value>...]], where the service's lister supports it (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--with-dependencies` |  | also import the resources the selection leaves out that the resources it keeps refer to, as far as the listing says (the VPC of a subnet, the resource group and virtual network of an Azure subnet), and those they refer to in turn, instead of reading them through data sources; adds no request to the cloud, and leaves out what another state or tool manages, what an exclude rule or an excluded entry names and what was not listed (see https://arkwarden-io.github.io/arkwarden-import/usage/#choosing-what-to-import) |

## arkwarden-import drift

Find what changed in the cloud since the generated roots were applied

```
arkwarden-import drift [output-directory] [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--accept` |  | write the cloud's values of the changes this rule matches into the code: all, or attribute=, type=, address= or root= with a pattern, such as attribute=tags.* (repeatable; with --keep and --rules, the last rule that matches a change decides) |
| `--catalogue` |  | directory of catalogue files (YAML) that add to or override what the built-in catalogue says about resource types: those the import used, whose arguments kept only in state aren't drift (see https://arkwarden-io.github.io/arkwarden-import/catalogue/) |
| `--config` |  | the import's configuration file, whose settings drift has, engine, terraform-path, engine-timeout, engine-parallelism and catalogue, apply where not given on the command line, and whose own modules the checks of the edited code leave to their owners |
| `--decisions` |  | decide the changes by this decisions file, which --write-decisions writes: each change's entry, else its rules and defaults; --accept and --keep decide after it |
| `--detailed-exitcode` |  | exit with 4 when a change is left that the next apply reverts or that can't be assessed, 5 when an accepted change failed verification, 0 when none |
| `--engine` | `terraform` | terraform or tofu: run Terraform or OpenTofu on the roots |
| `--engine-parallelism` | `0` | how many resources Terraform or OpenTofu plans and applies at once, as its -parallelism (default 0: its own default of 10); raise it for a very large root whose provider API allows more calls, lower it to ease rate limits |
| `--engine-timeout` | `1h0m0s` | longest time one Terraform or OpenTofu command, such as the plan of one root, may run; a root whose command takes longer fails (0: no limit) |
| `--environment` |  | for a root environments share, the environments to check it as, each with its backend settings and var files, or all for every one under its vars/; roots of more than one environment whose identity --config doesn't give need it |
| `--force-unlock` |  | run even when another run holds the output directory's lock, as when that run is stuck, or when the file system can't lock; a run that is killed releases the lock by itself |
| `--format` | `text` | text prints a line per root; json prints drift.json |
| `--keep` |  | keep the code's values of the changes this rule matches, which the next apply puts back, as it does for changes no rule matches: all, or a rule as --accept takes it (repeatable) |
| `--last-change` |  | look up who last changed each resource that drifted, with what call and when, in the cloud's audit log (AWS CloudTrail's 90-day event history, with cloudtrail:LookupEvents), for up to 50 resources a run, and add it to the report |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `-o`, `--out` | `infrastructure` | output directory of the import, as import's --out; the same as the argument |
| `--parallel` | `1` | how many roots to check at once; each runs its own Terraform, so memory use grows with it |
| `--root` |  | check only the roots whose path in the output directory, or a directory it is in, matches this pattern, such as aws/*/eu-west-2 (repeatable) |
| `--rules` |  | accept and keep rules from this file, one a line: accept or keep, then a rule as --accept takes it, such as keep type=aws_security_group; a rule alone is accepted, and blank lines and lines starting with # are skipped (repeatable; the rules join those of --accept and --keep in the order given) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--terraform-path` |  | Terraform or OpenTofu binary (default: on PATH; Terraform >= 1.5 or OpenTofu >= 1.6, or else the newest release of the minor version this build is tested with, downloaded and verified) |
| `--untrusted-roots` |  | Terraform ignores the roots' .terraform directories and any filesystem mirror, such as a terraform.d directory, and installs providers from their registries alone, as the MCP server runs drift; the roots' providers and modules still run, so check what they use first |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |
| `--write-decisions` |  | write this run's changes into the decisions file, --write-decisions=<file>, else --decisions, else drift.yaml in the output directory, which isn't applied unless --decisions names it: entries whose change is unchanged keep their decisions, new changes and those that changed again are undecided, and changes no longer found are dropped |

## arkwarden-import estate

Rank what nothing manages, from what discover listed (default directory: infrastructure)

```
arkwarden-import estate [output-directory] [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--format` | `markdown` | markdown prints the ranking as Markdown; json as JSON |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `-o`, `--out` | `infrastructure` | output directory of the import, as import's --out; the same as the argument |
| `--out-selection` |  | write a selection file that imports the highest of the ranking, and nothing else, to this file, which must not exist yet, to review and import with --selection |
| `--scope` |  | scope to rank, such as aws/123456789012/eu-west-2, with * for any text; repeat or comma-separate for several (default: all) |
| `--select-top` | `0` | with --out-selection, how many of the ranking the selection file takes, 1 to 500 (default 50) |
| `--selection` |  | selection file discover wrote (default: selection.yaml in the output directory, or in the current directory if no output directory is given) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--top` | `20` | how many of the ranking to keep, 0 for all |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |

## arkwarden-import export

Write the metadata of an import that a control plane may receive (default directory: infrastructure)

```
arkwarden-import export [output-directory] [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--command` |  | command whose run to describe: import, incremental, drift, discover, verify (default: the one whose report the output directory has, import if both; incremental, which has the import's report, and discover and verify, which have none of that kind, must be named) |
| `--commit-sha` |  | commit of the repository the configuration is from, 40 or 64 hexadecimal digits, for the OCSF inventory and findings (default: GITHUB_SHA) |
| `--config` |  | the import's configuration file, whose backend says where each root's state is, for the OCSF inventory and findings |
| `--drop-addresses` |  | leave resource addresses and root paths out of the documents that have them, such as the drift summary, the graph, the OCSF inventory and the OCSF findings |
| `--drop-tag` |  | tag key to leave out of the inventory; repeat or comma-separate for several |
| `--drop-tags` |  | leave all tags out of the inventory |
| `--entry-point` |  | how the run was started, for the run document's attribution: cli, action, mcp, control_plane (default: mcp if the MCP server started the run, else cli) |
| `--finished-at` |  | when the import finished, RFC 3339: the run document's finished_at and the generated_at of the inventory and the drift summary (default for generated_at: when the report was written) |
| `--hash-ids` |  | replace IDs and names in the inventory, and addresses (and, in the OCSF inventory and findings, paths) in the drift summary, the graph, the OCSF inventory and the OCSF findings, with HMAC-SHA256 hashes under a key you hold: from ARKWARDEN_IMPORT_EXPORT_KEY, or --hash-key-file; Azure resource IDs are lower-cased before hashing |
| `--hash-key-file` |  | file with the key --hash-ids hashes with (at least 16 bytes), instead of ARKWARDEN_IMPORT_EXPORT_KEY |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--mcp-client` |  | with --entry-point mcp, the name the MCP client gave the server, for the run document's attribution |
| `--mcp-elicited` |  | with --entry-point mcp, that the client's user confirmed the run when asked, for the run document's attribution |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `-o`, `--out` | `infrastructure` | output directory of the import, as import's --out; the same as the argument |
| `--out-file` |  | file to write the document to (default: standard output) |
| `--print-schema` |  | print the JSON Schema of the document --schema names, not the document |
| `--repo-url` |  | repository the configuration is committed to, for the OCSF inventory and findings, as its web address (default: GITHUB_SERVER_URL/GITHUB_REPOSITORY) |
| `--request-id` |  | ID a control plane gave to ask for this run, for the run document's request_id: 1 to 128 letters, digits, and . _ : - |
| `--schema` | `inventory` | document to write: inventory, run, gate, graph, drift-summary, ocsf-inventory, ocsf-findings |
| `--selection` |  | selection file discover wrote, for the OCSF inventory of --command discover: its reasons say what manages each resource the default rules left out (default: selection.yaml in the output directory, if there is one) |
| `--started-at` |  | when the import started, RFC 3339 (such as 2026-11-03T09:30:00Z): the run document's started_at |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |

## arkwarden-import fold

Fold similar resources of a Terraform directory into one with a for_each

```
arkwarden-import fold <directory> [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--dry-run` |  | write nothing; print what would be folded |
| `--json` |  | print what is folded as one JSON document: groups, moves, notes and files |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--only` |  | fold only the groups at these addresses, as a dry run prints them, such as aws_sqs_queue.sqs_queues (default: every group) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |

## arkwarden-import google

Generate Terraform configuration for the resources of Google Cloud projects

```
arkwarden-import google
```

| Flag | Default | Description |
|---|---|---|
| `--all` |  | import everything the default selection includes, without a selection file |
| `--allow-partial` |  | keep going when some services or resources fail to import, leaving them out of the output, and exit 3 instead of 1 |
| `--beta` |  | generate configuration for the google-beta provider instead of google, for resources and arguments only it has |
| `--catalogue` |  | directory of catalogue files (YAML) that add to or override what the built-in catalogue says about resource types: import IDs, arguments to leave out, default skips, data sources (see https://arkwarden-io.github.io/arkwarden-import/catalogue/) |
| `--check` |  | check the flags and exit without listing anything: what the configuration file sets too, and the selection file, managed state sources and catalogue they name, and with --policy the policy directories, conftest, and that the policies compile (discover judges no resource) |
| `--check-public-access` |  | work out which virtual machines are open to everyone on the internet, and on which ports, for export: the answers are kept in <out>/.arkwarden-import/exposure/, with no rule and no IP address, and the log gives counts only (see https://arkwarden-io.github.io/arkwarden-import/usage/#public-access) |
| `--config` |  | configuration file, which sets flags not given on the command line and the state backend of the generated roots |
| `--default-env` |  | environment, such as dev, of the resources no --env-tags tag places, which otherwise go to {out}/envs/shared/ |
| `--engine` | `terraform` | terraform or tofu: run Terraform or OpenTofu on the roots |
| `--engine-parallelism` | `0` | how many resources Terraform or OpenTofu plans and applies at once, as its -parallelism (default 0: its own default of 10); raise it for a very large root whose provider API allows more calls, lower it to ease rate limits |
| `--engine-timeout` | `1h0m0s` | longest time one Terraform or OpenTofu command, such as the plan of one root, may run; a root whose command takes longer fails (0: no limit) |
| `--env-tags` |  | tag or label keys, such as Environment, whose value names a resource's environment: roots per environment, under {out}/envs/{env}/, for {env} in --layout (default for {env}: Environment, environment, Env, env) |
| `--fold` | `none` | none keeps every resource as its own block; for_each writes three or more resources of one type, in one file, whose blocks differ only in literal values, such as queues that have other names, as one resource with a for_each keyed by their labels, with import blocks, and moved blocks for what a root generated again has in state, following them, where the plan stays the same; what it can't prove alike stays as it is, with the reason in the report (see https://arkwarden-io.github.io/arkwarden-import/output/#folding-similar-resources) |
| `--folders` |  | import every active project of these folder IDs, in their subfolders too |
| `--force-unlock` |  | run even when another run holds the output directory's lock, as when that run is stuck, or when the file system can't lock; a run that is killed releases the lock by itself |
| `--format` | `text` | text, or json to also print the import report as JSON on stdout (discover: a summary of what it listed, by what manages it) |
| `--id` |  | keep only the resources of a type with these IDs, as <type>=<id>[,<id>...] such as storage_bucket=my-logs; repeat for other types (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--ignore` |  | ignore list: the JSON document ArkWarden Cloud answers GET /api/v1/import/ignored with, naming resources not to import, whatever the selection, --with-dependencies or ownership say (see https://arkwarden-io.github.io/arkwarden-import/usage/#ignoring-resources) |
| `--imports-in-modules` |  | experimental: write the import blocks of the resources in generated local modules in each module's own imports.tf, with the import IDs its calls pass, instead of in the root's imports.tf; needs Terraform 1.16.1 or later (OpenTofu allows import blocks in the root module only), else the roots keep their import blocks, with a warning (see https://arkwarden-io.github.io/arkwarden-import/modules/#import-blocks-in-modules) |
| `--include-owned` |  | import resources whose tags or labels say another Terraform state or tool manages them (ManagedBy=Terraform, Pulumi, CloudFormation ..., aws:cloudformation:stack-name, goog-terraform-provisioned), which are left out by default |
| `--incremental` |  | add what is new to the roots earlier imports generated in --out, after the blocks of the file of its type, without changing what they have |
| `--layout` | `{out}/{provider}/{account}/{region}/` | directories of the generated roots, one root each, from {out}, {provider} (aws, azure or google), {account}, {region}, {service} and {env} (see --env-tags) |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--list-parallel` | `4` | how many services of an account and region, a subscription or a project to list at once |
| `--list-timeout` | `30m0s` | longest time to list one service in one account and region, subscription or project; a service that takes longer stops, keeps what it listed, and is reported as listed in part (0: no limit) |
| `--managed-state` |  | leave out what Terraform already manages, according to this state: state files, directories of them, or s3://bucket/prefix[?region=...&profile=...] (read with --profile unless it names one) gs://bucket/prefix or https://<account>.blob.core.windows.net/<container>/prefix (all their .tfstate objects), or tfc://<organization>/<workspace> (<prefix>* for several, ?host= for Terraform Enterprise); backend reads the configured S3, GCS or azurerm backend's state |
| `--match` |  | directory of an existing Terraform repository for the roots to match, read from its .tf files alone, locally (never its .tfvars or state): the Terraform and provider versions its roots require, main.tf or a file for each resource type, this or main for the only resource of a type, and, with --modules latest-untested, the versions of the registry modules it calls that --modules would call too (an untested version isn't called otherwise); what it doesn't settle, or what the verification gate's standards don't allow, stays as it is, and the report says which (import only; see https://arkwarden-io.github.io/arkwarden-import/usage/#matching-an-existing-repository) |
| `--merge-environments` | `true` | with environments: in the configuration file, merge the roots each stack (provider, region and {service}) has in its environments into one root they share, with what differs in vars/<env>/, where every environment's plan of it stays the same; false keeps a root per environment (see https://arkwarden-io.github.io/arkwarden-import/configuration/#environments) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--modules` | `registry` | registry moves clusters of resources into curated public modules (terraform-aws-modules, Azure Verified Modules and terraform-google-modules), at the release each adapter is tested with, where the plan stays the same, else into generated local modules; latest-untested calls each module's newest release instead; local uses generated local modules only; none keeps every resource in the root |
| `--organization` |  | import every active project of this organization ID, in its folders too (needs resourcemanager.projects.list and folders.list, as roles/browser grants) |
| `-o`, `--out` | `infrastructure` | directory to write the generated roots and the report to |
| `--owner-keys` |  | tag or label keys, tried in order, whose value says who owns a resource, for the report's owner and the selection file's owner rules; read from the tags the listing returned, with no request of their own (default: owner, Owner, team, Team; labels on Google Cloud are lowercase) |
| `--parallel` | `1` | how many projects of --projects, --organization or --folders and regions of --regions to import at once, in all; each runs its own Terraform, so memory use grows with it |
| `--policy` |  | directory of your own OPA policies (Rego) that conftest checks with: the generated roots in the verification gate (G5), where findings are listed and never fail the check, as the roots mirror the cloud, which rules in package inventory are not run on; and, with --selection, each entry of the selection file the rules in package inventory judge, before anything is read from the cloud (findings are advice unless --policy-fail-on says otherwise); repeat or comma-separate for several. Needs conftest on PATH (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import and https://arkwarden-io.github.io/arkwarden-import/output/#your-own-policies) |
| `--policy-fail-on` | `never` | with --selection and --policy, stop before anything is generated, and for a finding on the entries of the file before anything is read from the cloud, with exit code 6, when a selected resource has a finding of the --policy rules in package inventory at this level or above: failure (a deny rule), warning (a warn rule too) or never, which lists the findings and goes on; a resource the policies say nothing of, such as one whose tags weren't read, never stops it unless --policy-fail-on-unjudged is set (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import) |
| `--policy-fail-on-unjudged` |  | with --selection and --policy, stop before anything is generated, and for a finding on the entries of the file before anything is read from the cloud, with exit code 6, when a selected resource's tags weren't read, so that rules on tags couldn't judge it (see https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import) |
| `--policy-preview` |  | experimental: with --selection and --policy, generate the configuration in a scratch directory under <out>/.arkwarden-import instead of in --out, run the policies on it, and write what they find onto the entries of the selection file, with stage generated, so that resources can be left out before anything is written to --out; the same command without --policy-preview and with --resume then reuses the generated roots (see https://arkwarden-io.github.io/arkwarden-import/usage/#preview-the-generated-configuration) |
| `--print-accounts` |  | print the cloud accounts, subscriptions or projects the command would read, one "<provider> <account>" a line, and list nothing |
| `--projects` |  | projects to import |
| `--query-types` |  | resource types for the query service to list through Terraform's own list resources (terraform query, Terraform 1.14 or later), for types no other service lists, or @catalogued for the preset of those the catalogue knows; with --services query (see https://arkwarden-io.github.io/arkwarden-import/usage/#listing-through-terraform) |
| `--rate-limit` | `20` | most requests a second to each cloud API: per API host, and for AWS and Azure per account or subscription too (0: no limit) |
| `--regenerate` |  | generate the roots earlier imports generated in --out again, from scratch, with moved blocks for resources at other addresses, and removed blocks for those that go to another root it generates; a root whose resources would go where neither can follow them, or be left out, is left as it was and reported as failed |
| `--regions` | `[global]` | regions to import, each into roots of its own, such as global,europe-west1; global holds the resources that belong to no region |
| `--remove-gone` |  | with --incremental, remove from the roots the resources they have that the run found no longer in the cloud, where it listed every resource of their type and the roots aren't merged across environments: a removed block with destroy = false in moves.tf, so a plan makes state forget each without destroying anything (Terraform 1.7 or OpenTofu 1.10), and its resource and import blocks deleted; a resource another block still refers to is kept and reported |
| `--report-tags` |  | tag keys, such as owner,team, to count what was discovered, imported and managed by in the report, one table per key (discover: in its log and JSON summary) |
| `--resume` |  | skip the roots a previous run generated from the same resources and options, and generate again those it didn't finish, such as after a run that failed part way |
| `--reuse-inventory` |  | import from the resources arkwarden-import discover listed into the same --out, instead of listing them again |
| `--selection` |  | selection file from arkwarden-import discover, saying which resources to import (discover: the file to write, default selection.yaml) |
| `-s`, `--services` |  | services to import, such as cloud_asset,iam, or "*" for all (arkwarden-import services <provider> lists them) |
| `--skip` |  | services to leave out of --services, such as cloud_asset,iam |
| `--split-threshold` | `1500` | with the default --layout, how many resources a root may have: one with more goes by service instead, in a root for each under the same directory, so that each plan of it stays cheap (0: never split; a --layout of your own is never split; see https://arkwarden-io.github.io/arkwarden-import/output/#layout) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--tag` |  | keep only the resources with this tag, as <key>[=<value>[,<value>...]] such as env=prod, where the service's lister supports it (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--terraform-path` |  | Terraform or OpenTofu binary (default: on PATH; Terraform >= 1.5 or OpenTofu >= 1.6, or else the newest release of the minor version this build is tested with, downloaded and verified) |
| `--untrusted-roots` |  | run Terraform on the roots in --out as on roots that may come from someone else, as the MCP server runs an incremental import: Terraform keeps its working files for each root in a directory of its own, ignoring the root's .terraform and any filesystem mirror, and installs only the providers compiled in, from their registries alone; the roots' providers and modules still run, so check what they use first |
| `-v`, `--verbose` |  | log more, such as the requests to the cloud's APIs |
| `--where` |  | keep only the resources whose attribute at a dotted path has one of these values, as <path>[=<value>[,<value>...]], where the service's lister supports it (see https://arkwarden-io.github.io/arkwarden-import/usage/#filtering) |
| `--with-dependencies` |  | also import the resources the selection leaves out that the resources it keeps refer to, as far as the listing says (the VPC of a subnet, the resource group and virtual network of an Azure subnet), and those they refer to in turn, instead of reading them through data sources; adds no request to the cloud, and leaves out what another state or tool manages, what an exclude rule or an excluded entry names and what was not listed (see https://arkwarden-io.github.io/arkwarden-import/usage/#choosing-what-to-import) |

## arkwarden-import mcp

Serve arkwarden-import to AI agents over the Model Context Protocol (stdio)

```
arkwarden-import mcp [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--root` |  | directory the tools may read and write files in: selection files, output directories, reports and drift decisions files (default: the current directory, unless that is the root of a filesystem or the home directory) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |

## arkwarden-import pick

Choose in the terminal what a selection file imports

```
arkwarden-import pick [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--owner-keys` |  | tag or label keys, tried in order, whose value says who owns a resource, to show it and search by it (default: owner, Owner, team, Team; labels on Google Cloud are lowercase) |
| `--selection` | `selection.yaml` | selection file to edit, from arkwarden-import discover |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |

## arkwarden-import policy

Judge a selection file's entries against your OPA policies, offline

```
arkwarden-import policy [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--format` | `text` | text prints the summary and each finding; json prints the summary and the findings as JSON |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--policy` |  | directory of your own OPA policies (Rego, package inventory) to judge the entries with; repeat or comma-separate for several (required) |
| `--policy-exclude` |  | failure leaves out the resources that break a deny rule: include: false, with the rule in the entry's reason; off by default |
| `--selection` | `selection.yaml` | selection file to judge and update, from arkwarden-import discover |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |

## arkwarden-import report

Print the report of an import (default directory: infrastructure)

```
arkwarden-import report [output-directory] [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--format` | `text` | text prints the report as Markdown; json as JSON |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `-o`, `--out` | `infrastructure` | output directory of the import, as import's --out; the same as the argument |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |

## arkwarden-import services

List the services of a provider that --services takes

```
arkwarden-import services <provider>
```

| Flag | Default | Description |
|---|---|---|
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |

## arkwarden-import verify

Check generated roots again: format, validate, plan, standards, scanners, secrets, determinism, moves

```
arkwarden-import verify [output-directory] [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--catalogue` |  | directory of catalogue files (YAML) that add to or override what the built-in catalogue says about resource types: those the import used (see https://arkwarden-io.github.io/arkwarden-import/catalogue/) |
| `--config` |  | the import's configuration file, whose settings verify has, engine, terraform-path, engine-timeout, engine-parallelism, catalogue and policy, apply where not given on the command line |
| `--engine` | `terraform` | terraform or tofu: run Terraform or OpenTofu on the roots |
| `--engine-parallelism` | `0` | how many resources Terraform or OpenTofu plans and applies at once, as its -parallelism (default 0: its own default of 10); raise it for a very large root whose provider API allows more calls, lower it to ease rate limits |
| `--engine-timeout` | `1h0m0s` | longest time one Terraform or OpenTofu command, such as the plan of one root, may run; a root whose command takes longer fails (0: no limit) |
| `--environment` |  | for a root environments share, the environments to plan it as, each with its var files (default: every environment under its vars/) |
| `--force-unlock` |  | run even when another run holds the output directory's lock, as when that run is stuck, or when the file system can't lock; a run that is killed releases the lock by itself |
| `--format` | `text` | text prints a summary; json prints each root's checks as JSON |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `-o`, `--out` | `infrastructure` | output directory of the import, as import's --out; the same as the argument |
| `--parallel` | `1` | how many roots to check at once; each runs its own Terraform, so memory use grows with it |
| `--policy` |  | directory of your own OPA policies (Rego) that conftest checks the generated roots against in the verification gate (G5): findings are listed, never fail the check, as the roots mirror the cloud; rules in package inventory judge only the selection file of discover and are not run here; repeat or comma-separate for several. Needs conftest on PATH (see https://arkwarden-io.github.io/arkwarden-import/output/#your-own-policies) |
| `--root` |  | check only the roots whose path in the output directory, or a directory it is in, matches this pattern, such as aws/*/eu-west-2 (repeatable) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--terraform-path` |  | Terraform or OpenTofu binary (default: on PATH; Terraform >= 1.5 or OpenTofu >= 1.6, or else the newest release of the minor version this build is tested with, downloaded and verified) |
| `--untrusted-roots` |  | Terraform installs providers from their registries alone, never from a filesystem mirror, such as a terraform.d directory, and only those the roots are generated with, and a plan reads no TF_VAR_ environment variable, as the MCP server runs verify; the roots' providers and modules still run, so check what they use first |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |

## arkwarden-import version

Print which version of arkwarden-import this is

```
arkwarden-import version [flags]
```

| Flag | Default | Description |
|---|---|---|
| `--format` | `text` | text prints the version; json prints it with the clouds, engines, commit and contract version as JSON |
| `--lift-hashicorp-hold` |  | use the HashiCorp releases published on or after 5 December 2026, which are held back since the breach of HashiCorp's CI: set it only once HashiCorp confirms it has rotated its release signing keys (also ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--min-release-age` | `168h0m0s` | how old a provider release must be, by the registry's publication date, to be chosen for a new root, 0 for no minimum (also ARKWARDEN_IMPORT_MIN_RELEASE_AGE; see https://arkwarden-io.github.io/arkwarden-import/versions/) |
| `--stop-on-stdin-close` |  | stop as on the first Ctrl+C when standard input closes, for a program that runs arkwarden-import and can't send one, such as a client library on Windows: Terraform is interrupted, the report is written and the exit code is 130; what is written to standard input is discarded and nothing prompts there (also ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true; not for mcp, which serves on standard input) |
| `--verbose` |  | log more, such as the requests to the cloud's APIs |
