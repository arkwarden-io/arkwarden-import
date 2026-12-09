# Glossary

Words this documentation uses, in the order you meet them.

| Term | Meaning |
|---|---|
| **Estate** | Everything you run in one or more cloud accounts, subscriptions or projects. "A large estate" means thousands of resources. |
| **Provider** (in a command) | The cloud: `aws`, `azure` or `google`. `arkwarden-import aws` is the provider command for AWS. This is different from a Terraform provider such as `hashicorp/aws`. |
| **Import block** | A Terraform `import { to = ..., id = ... }` block. It tells Terraform to bring an existing resource into state at the next apply. |
| **Root** | One directory of Terraform files with its own state. ArkWarden Import writes one root for each AWS account and region, each Azure subscription and resource group, and each Google Cloud project and region. A root that holds more than `--split-threshold` resources is split by service. |
| **Selection file** | `selection.yaml`. `discover` writes it. It lists each resource with `include: true` or `false`, and the import brings in only what it includes. |
| **Discover** | `arkwarden-import discover <provider>`. It lists resources into the selection file and changes nothing else. |
| **Picker** | The terminal screen that `discover` and `pick` open on the selection file. |
| **Service** | One kind of listing, named with `--services`, such as `vpc` or `ec2_instance`. A service lists one or more Terraform resource types. `arkwarden-import services <provider>` lists them. |
| **Opt-in service** | A service that `--services='*'` does not include. You must name it. |
| **Lister** | The code that lists one service. You will see the word in the developer docs. |
| **Inventory** | What `discover` saved of its listing, under `<out>/.arkwarden-import/inventory`. `--reuse-inventory` imports from it. It is as sensitive as state. |
| **Checkpoint** | A record, under `<out>/.arkwarden-import/`, of what an import did for each root. `--resume`, `--regenerate` and `--incremental` read it. |
| **Verification gate** | Eight checks run on every root after it is generated. See below. Also just "the gate". |
| **G1 to G8** | The names of the eight checks. G3 is the plan check: the plan must import every resource and change nothing else. |
| **Curated module** | A public registry module, such as `terraform-aws-modules/vpc/aws`, that ArkWarden Import calls in place of a cluster of resources, but only when the plan stays the same. AWS and Google Cloud have them. No Azure module is called yet. |
| **Adapter** | The code that maps a cluster of resources onto one curated module's inputs. |
| **Generated local module** | A module ArkWarden Import writes into the root for two or more resources of the same shape. |
| **Managed state** | A Terraform state you pass with `--managed-state`. Resources in it are left out of the import, so nothing is in two states. |
| **Drift** | A change in the cloud since you applied a root. `arkwarden-import drift` finds it. |
| **`rejected.hcl`** | The resources Terraform could not import, with its errors. Terraform does not load the file. |
| **Report** | `infrastructure/_reports/report.md` and `report.json`. They say what was imported, what was left out, and why. |

## The verification gate

| Check | Passes when |
|---|---|
| G1 format | `terraform fmt` has nothing to change. |
| G2 validate | `terraform validate` passes. |
| G3 plan | The plan imports every resource and changes nothing else. |
| G4 standards | The root follows the output standard: pinned versions, typed variables and so on. |
| G5 scanners | The scanners on `PATH` (tflint, trivy, checkov) run. With none installed, the check is skipped and does not fail the import. |
| G6 secrets | No written file holds a secret value. |
| G7 determinism | The configuration calls no function whose result changes between runs. |
| G8 moves | The `moved` and `removed` blocks are ones Terraform accepts. |

The full rules are in [Output](output.md#verification-gate).
