<picture>
  <source media="(prefers-color-scheme: dark)" srcset="https://raw.githubusercontent.com/arkwarden-io/.github/main/brand/logo-white.svg">
  <img alt="ArkWarden" src="https://raw.githubusercontent.com/arkwarden-io/.github/main/brand/logo-black.svg" width="240">
</picture>

# ArkWarden Import

[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/arkwarden-io/arkwarden-import/badge)](https://scorecard.dev/viewer/?uri=github.com/arkwarden-io/arkwarden-import)

ArkWarden Import generates Terraform configuration for infrastructure that already exists. It lists your resources, writes an `import` block for each, and has Terraform (or OpenTofu) generate the configuration with `plan -generate-config-out`. It then tidies that configuration and checks that it plans with no changes.

The output is a set of *roots*. A root is one directory of Terraform files with its own state. See the [glossary](docs/glossary.md) for this and a few other terms.

- **Clean code, not a dump:**
    - Resources refer to each other, not to IDs.
    - Shared tags become a local.
    - Secrets become variables.
    - Clusters of resources become calls of curated modules (AWS and Google Cloud; no Azure module is called yet).
- **Checked, not hoped:**
    - A tidying step is kept only if a new plan still shows no changes.
    - Each root then goes through eight checks, the "verification gate": format, validate, a plan with no changes, the output standard, scanners (tflint, trivy and checkov, whichever are installed: none installed, and that check is skipped), secrets, determinism and moved blocks.
    - A report says what was imported, what was left out, and why.
- **Read-only:** it never changes your cloud resources or your state, with [one exception for HCP Terraform workspaces](docs/drift.md#backends-that-write-when-opened) in `drift`. To test its own work, it applies an import-only plan to a private state file in a temporary directory, then deletes that file. [Permission templates](docs/permissions.md) give each cloud a least-privilege read-only role.
- **AWS, Azure and Google Cloud**, with Terraform or OpenTofu, from the command line, a [GitHub Action](action/README.md), [GitLab CI or Azure Pipelines](docs/ci.md), or an [AI agent over MCP](docs/mcp.md).

Terraform's own [`terraform query`](https://developer.hashicorp.com/terraform/cli/commands/query) and HCP Terraform's Search & Import suit a handful of resources; ArkWarden Import is for whole accounts, subscriptions and projects (see [ArkWarden Import and Terraform's own import](docs/index.md#arkwarden-import-and-terraforms-own-import), and the [comparison with other tools](docs/compare.md)).

Licensed under [AGPL-3.0-only](LICENSE). The documentation is also published at [arkwarden-io.github.io/arkwarden-import](https://arkwarden-io.github.io/arkwarden-import/). The [guide on arkwarden.io](https://arkwarden.io/docs/import?utm_source=github-readme&utm_campaign=import) shows how to run it from ArkWarden Cloud, and the [product page](https://arkwarden.io/products/import?utm_source=github-readme&utm_campaign=import) says what it does.

## Documentation

- [Quickstart](docs/quickstart.md): check credentials, list, choose, import and plan, on AWS, Azure or Google Cloud. [Glossary](docs/glossary.md), [FAQ](docs/faq.md) and [Windows and PowerShell](docs/windows.md).
- [Install](docs/install.md): releases, the container image, the install script, pip and npm, Go.
- [Usage](docs/usage.md): commands, choosing what to import, services and filters, day-to-day runs, and which options go together.
- [Audit](docs/audit.md): what in an account no Terraform state or other tool manages, without importing anything.
- [Drift](docs/drift.md) and [Estate](docs/estate.md): what changed in the cloud since you applied, and a ranked view of what nothing manages.
- [Export](docs/export.md): the metadata of an import as JSON documents, for a control plane or to keep.
- [Configuration](docs/configuration.md): the configuration file and the state backend.
- [Output](docs/output.md): what each root holds, applying it, how the configuration is tidied, the report and the verification gate.
- [Modules](docs/modules.md): the curated modules clusters of resources move into, your own modules, and generated local modules.
- [Permissions](docs/permissions.md): read-only access for AWS, Azure and Google Cloud.
- [Comparison with other tools](docs/compare.md): the other open-source importers, `gcloud` bulk-export and `terraform query`, and where each fits.
- [Moving from another importer](docs/migrating.md) · [Adopting into an existing state](docs/adopting.md): bring what you manage, and what you don't, under one set of roots.
- [Performance](docs/performance.md): measured times and memory for estates of thousands of resources, and how to tune an import.
- [Troubleshooting](docs/troubleshooting.md): what an error message or exit code means, and what to do.
- [Terraform or OpenTofu](docs/terraform-or-opentofu.md) and [Coverage and limits](docs/limits.md): which engine does what, and what is and is not imported.
- [Provider and Terraform releases](docs/versions.md): which releases are chosen, and the hold on recent HashiCorp ones. [Clean-plan rate](docs/clean-plan-rate.md): the share of imported resources whose generated Terraform plans with no changes.
- [Provider errors](docs/provider-errors.md): what Terraform's `generate-config` and plan errors mean, what is in `rejected.hcl`, and the provider bugs to know.
- [GitHub Action](action/README.md): scheduled imports that open a pull request.
- [GitLab CI and Azure Pipelines](docs/ci.md): templates for scheduled imports that open a merge request or pull request.
- [AI agents (MCP)](docs/mcp.md) · [Catalogue](docs/catalogue.md) · [Command-line reference](docs/reference/cli.md)

## Install

On Linux and macOS, including AWS CloudShell, Azure Cloud Shell and Google Cloud Shell once cosign is there ([Install](docs/install.md#in-a-cloud-shell) shows how):

```sh
curl -fsSL https://raw.githubusercontent.com/arkwarden-io/arkwarden-import/main/install.sh | ARKWARDEN_IMPORT_CLOUD=aws sh
```

There is one build for each cloud, `aws`, `azure` or `google`; the command is `arkwarden-import` in all of them. The script installs the latest release of the cloud you name into `~/.local/bin`, after checking its [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) signature and its checksum. The other ways are in [Install](docs/install.md):

- a [release](https://github.com/arkwarden-io/arkwarden-import/releases) archive of your cloud for Linux, macOS or Windows, on amd64 or arm64: on Windows, use the zip;
- the container image `ghcr.io/arkwarden-io/arkwarden-import:latest-aws` (or `-azure`, `-google`), with Terraform and OpenTofu included;
- `pip install "arkwarden-import[aws]"` or `npm install @arkwarden/import-aws` (`azure` or `google` likewise), from version 0.1.2;
- `go install -tags minimal,aws github.com/arkwarden-io/arkwarden-import@latest` (`azure` or `google` likewise), with Go 1.27 or later;
- the [GitHub Action](action/README.md), in a workflow.

ArkWarden Import needs Terraform 1.5 or later, or OpenTofu 1.6 or later with `--engine=tofu`. If there is none on `PATH`, it downloads the newest Terraform 1.17 release (OpenTofu 1.13) and checks its signature; see [Terraform or OpenTofu](docs/terraform-or-opentofu.md). It also needs credentials that can read the resources: the [permission templates](docs/permissions.md) grant read-only access on each cloud.

`arkwarden-import version` checks the install. `arkwarden-import --help` lists the clouds your build has: a build for one cloud has no commands for the others, and `arkwarden-import azure` in an `aws` build fails with `unknown command "azure"`. If `~/.local/bin` is not on your `PATH`, the script says so; add it. On Windows, use the zip and the [PowerShell commands](docs/windows.md).

## Import

The steps are the same on every cloud:

1. `arkwarden-import discover <provider>` lists the resources into `selection.yaml`, and opens the picker on it in a terminal (`--pick=false` skips the picker). By default it leaves out what the cloud creates itself and what another tool manages, with the reason.
2. Review `selection.yaml`: each resource has `include: true` or `false`. `arkwarden-import pick --selection selection.yaml` opens the picker again.
3. `arkwarden-import <provider>`, with the same flags and `--selection=selection.yaml`, writes the roots under `infrastructure/` and a report in `infrastructure/_reports/`. There is a root for each account and region. On Azure, there is one for each subscription and resource group. On Google Cloud, one for each project and region.

`--all` in place of `--selection` imports everything the default selection includes, without a file. See the [Quickstart](docs/quickstart.md), which has a check of your credentials for each cloud, and [Usage](docs/usage.md). If a step fails, see [Troubleshooting](docs/troubleshooting.md).

### AWS

```sh
aws sts get-caller-identity --profile prod    # check who you are first
arkwarden-import discover aws --profile prod --services=vpc,subnet,sg,s3 --regions=eu-west-2,us-east-1
arkwarden-import aws --profile prod --services=vpc,subnet,sg,s3 --regions=eu-west-2,us-east-1 --selection=selection.yaml
```

For several accounts, add `--accounts=111111111111,222222222222` or `--organization`: each account is reached through the role `--assume-role` names. See [AWS](docs/aws.md).

### Azure

```sh
az login
export ARM_SUBSCRIPTION_ID=<subscription ID>
az account show                                # check who you are first
arkwarden-import discover azure --services=resource_graph --resource-group=web
arkwarden-import azure --services=resource_graph --resource-group=web --selection=selection.yaml
```

Without `--resource-group`, the import covers the whole subscription; it takes several groups, repeated or comma-separated (`--resource-group=web,data`). For several subscriptions, use `--subscriptions=<ID>,<ID>` or `--management-group=<group ID>`. See [Azure](docs/azure.md).

### Google Cloud

```sh
gcloud auth application-default login
gcloud auth application-default print-access-token > /dev/null   # check the credentials work
arkwarden-import discover google --services='*' --projects=my-project --regions=global,europe-west2
arkwarden-import google --services='*' --projects=my-project --regions=global,europe-west2 --selection=selection.yaml
```

`--regions` is `global` by default; import `global` with your regions. For several projects, use `--projects=<ID>,<ID>`, `--organization=<organization ID>` or `--folders=<folder ID>,<folder ID>`. See [Google Cloud](docs/google.md).

## Apply the generated roots

ArkWarden Import writes configuration and no state. Each root holds the generated configuration and `imports.tf`, with one `import` block per resource. You don't create or edit a state file first: the first `terraform apply` writes it.

```sh
cd infrastructure/aws/123456789012/eu-west-2
terraform init    # the backend in backend.tf, or local state without one
terraform plan    # imports every resource, changes nothing
terraform apply   # writes the resources into the state, changes no value in the cloud
rm imports.tf     # the resources are in the state
```

On Google Cloud, the provider also updates each labelled resource to the labels it already has, so apply with credentials that may update those resources, not the read-only role (see [Applying the roots](docs/output.md#applying-the-roots)).

- **State:** a `backend` (`s3`, `azurerm` or `gcs`) in the [configuration file](docs/configuration.md) gives each root a `backend.tf` with a state key of its own, and `arkwarden-import bootstrap --config <file>` writes a root that creates the storage. Without one, each root keeps local state in `terraform.tfstate`.
- **Secrets:** ArkWarden Import never writes a secret value. Each secret becomes a `sensitive` variable in `variables.tf`, without a default: set it before planning, from your secret store or with `TF_VAR_<name>`. The root's README lists them. Where the name says it is a password or another secret, even a short or common value such as `admin` counts. The limit: a secret that isn't in a credential format, under a name that doesn't say it is one (a tag named `note` or `token_type`), can stay in the code, so look at your tags before you commit (see [Secrets](docs/output.md#secrets)).
- **Resources another state manages:** import with `--managed-state` pointing at that state, and they are left out, so no resource ends up in two states.
- **`rejected.hcl`:** what Terraform couldn't import, with its errors. Terraform doesn't load it: fix a resource and move its blocks back, or leave it out (see [Provider errors](docs/provider-errors.md)).

See [Applying the roots](docs/output.md#applying-the-roots).

## Day to day

| To | Use |
|---|---|
| Add new resources to the roots | `discover` again (it marks them `new`), review them, then run the provider command with `--selection` and `--incremental`; add `--managed-state` once `imports.tf` is deleted |
| Finish a run that failed part way | The same command with `--resume` |
| Generate the roots again | `--regenerate`; resources at other addresses get moved blocks, and those that go to another root it generates get removed blocks: apply the root they leave first |
| Import what `discover` just listed | `--reuse-inventory`, instead of listing again |
| Check roots after editing them | `arkwarden-import verify`, before deleting `imports.tf` |
| See what changed in the cloud since applying | `arkwarden-import drift`: which changes the next apply would revert (see [Drift](docs/drift.md)) |
| Rank what nothing manages | `arkwarden-import estate`, after `discover` (see [Estate](docs/estate.md)) |
| Translate a CloudFormation template from a file | `arkwarden-import cfn convert <template>` writes Terraform files for it (see the [command-line reference](docs/reference/cli.md#arkwarden-import-cfn-convert)) |
| Print the report again | `arkwarden-import report`, with `--format json` for JSON |
| Import faster | `--parallel` for accounts and regions (default 1), `--list-parallel` for services (default 4) |
| Lay out the roots | `--layout`, and `--env-tags` for roots per environment |
| Choose modules | `--modules`: `registry` (the default), `latest-untested`, `local` or `none`; your own modules in the configuration file |
| Follow your repository's style | `--match <dir>`: the roots take the Terraform and provider versions, file layout, `this` or `main` labels and (with `--modules latest-untested`) module versions of your existing Terraform repository, where it settles them; the report says what matched |
| Fold similar resources into `for_each` | `--fold for_each`: three or more resources of one type, in one file, that differ only in literal values become one resource with a `for_each`, with import and moved blocks following them |
| Write IAM policies as policy documents | `--policy-style document` (AWS): `aws_iam_policy_document` data sources instead of `jsonencode` calls, where they write the same policy |
| Import less | `--services`, `--skip`, `--id`, `--tag`, `--where` |
| Import one application | `discover --app <ID, ARN or tag:key=value>`: the selection includes it and everything it refers to, and leaves out the rest (`--app-dependents` adds what refers to it; see [Choosing what to import](docs/usage.md#choosing-what-to-import)) |
| Accept a partial import | `--allow-partial` |
| Script it | `--format json`: the report on stdout, logs on stderr |
| Run it in CI | The [GitHub Action](action/README.md) |
| Use it from an AI agent | `arkwarden-import mcp` (see [AI agents](docs/mcp.md)) |

`-v` means `--verbose` after a provider command, and `--version` on its own.

The exit code is 0 when everything was imported, 1 when something wasn't (3 with `--allow-partial`), 2 when the import couldn't run, and 130 or 143 when it was interrupted or terminated (see [Troubleshooting](docs/troubleshooting.md#exit-codes)). [Day to day](docs/usage.md#day-to-day) has more.

## Governed adoption without HCP Terraform

Reviewed pull requests, a selection file, drift checks and signed evidence, from a GitHub workflow and your repository's own review rules (see [Adopting](docs/adopting.md#governed-adoption-without-hcp-terraform)):

```yaml
      - uses: arkwarden-io/arkwarden-import@<sha>
        with:
          version: v0.1.4
          provider: aws
          services: vpc,subnet,sg,s3,iam
          regions: eu-west-2
          selection: selection.yaml     # reviewed and committed: only what it includes is imported
          pull-request: "true"          # the result arrives as a pull request to review
          drift: report                 # decisions file to review, then drift: accept
          sign-evidence: "true"         # signed report and export documents in the pull request
```

## Options that go together

- A provider command needs `--selection` or `--all`, not both; `discover` refuses `--all`.
- `--services` is required, on the command line or in the configuration file.
- `--incremental` with `--resume` generates a root whose import didn't finish again, then adds to it.
- `--regenerate` or `--incremental`, not both; without either, an import into a root an earlier import finished is refused.
- `--incremental` finds what a root has from its import blocks or its checkpoint; without either, pass `--managed-state`.
- `--managed-state=backend` needs an S3, GCS or azurerm backend in the configuration file. Without one the run fails before it lists anything, and `--check` catches it, with `--managed-state=backend needs an S3, GCS or azurerm backend in the configuration file`.
- A `--layout` of your own starts with `{out}/`, contains `{account}` for several accounts, subscriptions or projects (on AWS, with any `--accounts` or `--organization`), and `{env}` with `--env-tags`.
- On AWS, `--accounts` or `--organization`, not both, and `--assume-role` with `{account}`.
- Azure's `--subscriptions` and `--management-group`, and Google Cloud's `--projects`, `--organization` and `--folders`, add up.

See [Options that go together](docs/usage.md#options-that-go-together) for the full list.

## How it works

1.  The provider's listers (the code that lists one service) call the cloud's APIs and record each resource's type, ID and attributes. The [catalogue](docs/catalogue.md) turns them into the ID Terraform imports the resource by, and says which resources the default selection leaves out.
2.  The selection decides which of them to import (see [Choosing what to import](docs/usage.md#choosing-what-to-import)).
3.  ArkWarden Import writes an `import` block for each one into a root, and runs `terraform plan -generate-config-out` (or `tofu`), so the provider itself reads every resource and writes its configuration.
4.  It tidies the generated configuration: references between resources, shared tags and identifiers as locals, secrets as variables, and clusters of resources as module calls. Each change is kept only if a new plan shows no extra changes.
5.  It runs the verification gate (eight checks) on every root and writes a report.

ArkWarden Import reads the cloud and writes files. It never changes your cloud resources or your state, except that `drift` can [create a missing HCP Terraform workspace](docs/drift.md#backends-that-write-when-opened). To check its work once, it applies an import-only plan to a private state file in a temporary directory, which it removes afterwards. No provider writes to the cloud. `terraform apply` on a generated root records the imported resources in your state without changing them.

## Supported providers

- [AWS](docs/aws.md)
- [Azure](docs/azure.md)
- [Google Cloud](docs/google.md)

Each uses the cloud's inventory APIs and the [catalogue](docs/catalogue.md), and has end-to-end tests on an emulator on every pull request. Each is also tested against a real AWS account, Azure subscription and Google Cloud project with the read-only permission templates. [Coverage and limits](docs/limits.md) says what is and is not covered. To add a provider, see [Adding a provider](docs/development.md#adding-a-provider).

## Privacy

ArkWarden Import collects no telemetry and sends nothing to its authors or anyone else. The one exception is the GitHub Action, which sends the run's export documents to a control plane only if you set `control-plane-url`. A run connects only to your clouds' APIs, the registries Terraform downloads providers and modules from, the state you point it at, and HashiCorp's release site when it has to download Terraform. [Privacy](docs/privacy.md) lists every connection and every file it writes.

## Contributing

Contributions are welcome. [CONTRIBUTING.md](CONTRIBUTING.md) describes the workflow: branches and pull requests against `main`, commit messages, the checks CI runs, and how to rewrite golden files and generated docs on GitHub without a local Go toolchain. [docs/development.md](docs/development.md) is the reference for how the code is written: the layout, the conventions, the tests and the checks behind them. The [documentation](docs/index.md) explains how ArkWarden Import works from the user's side. Report vulnerabilities privately, as [SECURITY.md](SECURITY.md) says, and follow the [code of conduct](CODE_OF_CONDUCT.md).

## Licence

ArkWarden Import is licensed under the [GNU Affero General Public License, version 3 only](LICENSE) (AGPL-3.0-only). Three parts it embeds have other licences, and [NOTICE](NOTICE) names the releases they come from (see also [Licences](docs/catalogue.md#licences)):

- The schema metadata (`internal/catalogue/schemameta/*.json.gz`), the defaults and argument constraints read out of the HashiCorp Terraform providers' code, is MPL-2.0, as those providers are ([LICENSES/MPL-2.0.txt](LICENSES/MPL-2.0.txt)).
- OPA's capabilities file (`internal/engine/gate/conftest_capabilities.json`) is Apache-2.0, as OPA is ([LICENSES/Apache-2.0.txt](LICENSES/Apache-2.0.txt)).
- The JSON Schemas of the documents `arkwarden-import export` writes (`schemas/*.schema.json`) are Apache-2.0, so that any tool can validate the documents and generate types from them.

A commercial licence is also available for organisations that cannot use ArkWarden Import under the AGPL, for example to embed it in a closed-source product or to run a modified version as a service without publishing the changes. Contact [contact@arkwarden.io](mailto:contact@arkwarden.io). The third-party parts named above stay under their own licences either way.

## Trade marks

ArkWarden™ is a trade mark of ArkWarden Ltd. Terraform is a trademark of HashiCorp, Inc. OpenTofu is a trademark of The Linux Foundation. AWS is a trademark of Amazon.com, Inc. or its affiliates. Azure is a trademark of Microsoft Corporation. Google Cloud is a trademark of Google LLC. GitHub is a trademark of GitHub, Inc. Other names are trademarks of their owners. ArkWarden is not affiliated with, endorsed by or sponsored by any of them; their names are used only to say what the software works with.
