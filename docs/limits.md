# Coverage and limits

What ArkWarden Import imports, what it does not, and why. It is not a promise of everything in an account. It imports the resource types it knows how to list and that Terraform can import, and reports the rest.

## What is covered

Counts are Terraform resource types, from the [services reference](reference/services.md):

| Cloud | Services | Resource types | Opt-in services add |
|---|---|---|---|
| AWS | 106 | 276 | 26 more types, from 3 of the 4 opt-in services (the 4th is `query`) |
| Azure | 5 | 48 | 9 more types, from 4 of the 9 opt-in services (the others list types `resource_graph` already lists, or `query`) |
| Google Cloud | 5 | 99 | none (the opt-in `query` service lists types you name) |

A service is one named listing, such as `vpc` or `resource_graph`. The numbers differ because AWS lists service by service, while Azure and Google Cloud list most of a project through an inventory API (Azure Resource Graph, Cloud Asset Inventory). The counts are a count, not a limit: the `query` service lists any type with a list resource in the provider (Terraform 1.14 or later).

**Opt-in services** are left out of `--services='*'`. Name them to use them. On AWS they are services at end of life (WAF Classic, MediaStore). On Azure they list through Resource Manager what `resource_graph` also lists, or settings such as diagnostic settings that need a request for each resource.

## Not imported, by design

The read-only permission templates deny reading data, so these fail or are left out:

- AWS: SSM `SecureString` parameters (the template denies `kms:Decrypt`), and the contents of S3 objects, DynamoDB items, queue messages and similar. Only configuration is read.
- Google Cloud: a Memorystore for Redis instance with AUTH enabled fails with `Error reading AuthString`.
- Azure: the settings of a storage account's queue and table services need the account's keys, which Reader can't list. The default selection leaves them out.
- Secret values are never written. They become sensitive variables without defaults, or are left out when the cloud never returns them.

See [Permissions](permissions.md).

## Not imported, because nothing lists it

Some types are not listed, or not importable:

- Google Cloud: bucket notifications and ACLs, monitoring groups, SSL certificates the catalogue can't tell apart, and folder and organization IAM. See [Types that aren't listed](google.md#types-that-arent-listed).
- Azure: types azurerm has no resource for. `--azapi` imports some of them as `azapi_resource`. See [Resources azurerm has no type for](azure.md#resources-azurerm-has-no-type-for).
- Anything inside a resource, such as S3 objects or table rows.

`discover` lists only the types Terraform can import. The report counts the others as not importable.

## Filters

- `--tag` works for three AWS services: `ec2_instance`, `ebs` and `api_gateway`. No Azure lister takes `--tag` or `--where`. To choose by tag anywhere, use the rules of the selection file ([Filtering](usage.md#filtering)).
- `discover` reads tags only for some types. On AWS that leaves out IAM roles and users. The import reads their tags from the generated configuration instead.

## Modules

Curated modules exist for AWS and Google Cloud only. **No Azure module is called yet.** The Azure Verified Modules that ArkWarden Import has adapters for (managed identity, Redis cache, Service Bus namespace) accept azurerm below 5 only, and the others manage their resources through `azapi_resource`, which cannot pass the zero-change plan check. So Azure resources stay in the root, or move into a generated local module where two or more in a root have the same shape. The report says why. See [Azure modules](azure.md#modules) and [Modules](modules.md).

## Provider releases that are held back

Two provider releases generate configuration that Terraform rejects, so the roots pin below them:

| Provider | Held below | Roots pin |
|---|---|---|
| `hashicorp/aws` | 6.74.0 | `~> 6.73.0` |
| `hashicorp/azurerm` | 5.16.0 | `~> 5.15.0` |

See [Provider errors](provider-errors.md).

## Size

A root of more than 1,500 resources is split by service (`--split-threshold`). ArkWarden Import warns above 2,000 resources in one root. See [Performance](performance.md) for times and memory.

## Other limits

- An import covers projects on Google Cloud, not folders or organizations themselves. `--folders` and `--organization` only name the projects.
- State from Terraform 0.11 or earlier is refused by `--managed-state`.
- Terraform and OpenTofu differ in a few features ([Terraform or OpenTofu](terraform-or-opentofu.md)).
