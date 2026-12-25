# ArkWarden Import and other tools

Several tools turn infrastructure that already exists into Terraform. This page says what each one does and where ArkWarden Import differs, so that you can pick the one that fits. It was checked against each tool's repository and documentation on 30 November 2026; terracognita's providers and what `terraform query` does with secrets were checked again on 23 December 2026. Tools change, so check theirs too.

## At a glance

| Tool | State on 30 Nov 2026 | Covers | Writes configuration by |
|---|---|---|---|
| ArkWarden Import | Active | AWS, Azure, Google Cloud | The provider's own `plan -generate-config-out`, then tidied and checked |
| [Terraformer](https://github.com/GoogleCloudPlatform/terraformer) | Archived on 16 March 2026; last release 0.8.30, March 2025 | 44 providers, including IBM Cloud, OpenStack, Kubernetes and many SaaS services | Its own listers, then the provider's read, with the provider plugin you install |
| [terracognita](https://github.com/cycloidio/terracognita) | Last release 0.8.4, May 2023; housekeeping commits since | AWS, Azure, Google Cloud, vSphere (6 types) | Providers built in, at the versions it vendors (its own forks for AWS and Azure) |
| [aztfexport](https://github.com/Azure/aztfexport) | Active (v0.21.0, November 2026), maintained by Microsoft | Azure | The state Terraform reads, converted to configuration |
| [Former2](https://github.com/iann0036/former2) | Light maintenance; no tagged releases | AWS | A mapping from CloudFormation's model, in the browser or a small CLI |
| [`gcloud beta resource-config bulk-export`](https://cloud.google.com/sdk/gcloud/reference/beta/resource-config/bulk-export) | Beta | Google Cloud | Config Connector's conversion |
| [`terraform query`](https://developer.hashicorp.com/terraform/cli/commands/query) | Generally available in Terraform 1.14 and later | Any provider with list resources: 290 AWS, 132 azurerm and 165 google types | The provider's `-generate-config-out` |

## What each does

| | ArkWarden Import | Terraformer | terracognita | aztfexport | Former2 | gcloud bulk-export | `terraform query` |
|---|---|---|---|---|---|---|---|
| Terraform and OpenTofu | Both | Terraform | Terraform | Terraform (OpenTofu is a [request](https://github.com/Azure/aztfexport/issues/582)) | n/a | n/a | Terraform; OpenTofu has [no `query` yet](https://github.com/opentofu/opentofu/issues/3787) |
| Latest provider release | Yes, except two [held back](limits.md#provider-releases-that-are-held-back) for a provider bug | The release you install | The release it vendors | Yes | Partly | Config Connector | Yes |
| Secrets kept out of the files | Yes, as variables | No | No | Optional masking | No | No | Those the provider marks sensitive |
| References between resources | Yes, across roots too | Yes (`--connect`, on by default), as remote state | Yes, matched by value | By ID, plus `depends_on` | Related resources | No | No |
| Locals, modules, shared tags | Yes | No | Generated modules | No | No | No | No |
| A plan with no changes, checked | Yes | No | No | No | No | No | No |
| Drift | Yes | No | No | No | No | No | No |
| Selection before the import | A reviewed file, and a picker | A `plan.json` | Filters | A mapping file, and a terminal picker | Ticking rows | Resource type lists | A query file |
| A report and JSON Schemas | Yes | No | No | No | No | No | No |
| Writes state | No: it writes `import` blocks | Yes | Yes | Yes, or configuration only | No | No | No |

## Where the others are the better choice

- **Other kinds of provider.** Terraformer covered Kubernetes, OpenStack, IBM Cloud and many SaaS services such as Datadog, Okta and Cloudflare. ArkWarden Import covers AWS, Azure and Google Cloud only.
- **VMware vSphere.** terracognita reads six vSphere types. ArkWarden Import has no vSphere support.
- **A handful of resources in Terraform or HCP Terraform.** `terraform query`, or HCP Terraform's Search & Import, is first-party and needs nothing else installed. ArkWarden Import also uses it as one of its sources, for types it has no lister for (see [Listing through Terraform](usage.md#listing-through-terraform)). See [ArkWarden Import and Terraform's own import](index.md#arkwarden-import-and-terraforms-own-import).
- **One Azure resource group, with a terminal picker.** aztfexport lets you rename and retype each resource as you go, and it is maintained by Microsoft. ArkWarden Import takes decisions from a selection file, and tidies and checks what it writes.
- **CloudFormation, CDK or Pulumi output.** Former2 writes those as well as Terraform.
- **Kubernetes-style YAML of Google Cloud.** `gcloud` bulk-export writes Config Connector resources.

## Where ArkWarden Import differs

- **It uses your Terraform and the latest provider.** terracognita vendors old copies of the providers, and Terraformer needed matching provider plugins installed by hand. ArkWarden Import runs the Terraform or OpenTofu you have, or downloads Terraform, and `terraform init` fetches the provider (see [Terraform can't be found or downloaded](troubleshooting.md#terraform-cant-be-found-or-downloaded)).
- **It writes configuration, and no state.** Terraform brings each resource into the state when you apply the `import` blocks, so there is no state version to upgrade and no `replace-provider` step. See [Applying the roots](output.md#applying-the-roots).
- **It tidies, then proves it.** A change to the generated configuration is kept only if a new plan shows no extra changes, and every root goes through the [verification gate](output.md#verification-gate).
- **Secrets stay out.** A secret value becomes a `sensitive` variable without a default (see [Secrets](output.md#secrets)).
- **It keeps going.** `arkwarden import drift` finds what changed in the cloud since you applied, and `--incremental` adds new resources to roots in use (see [Drift](drift.md) and [Adopting into an existing state](adopting.md)).
- **It reports.** `report.json` has a JSON Schema, so a pipeline can read what was imported, left out and why (see [Report](output.md#report)).

## Moving from another tool

See [Moving from Terraformer or terracognita](migrating.md) and, for what you already manage with Terraform, [Adopting into an existing state](adopting.md).
