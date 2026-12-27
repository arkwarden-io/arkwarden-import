# Provider errors

ArkWarden Import has Terraform (or OpenTofu) write the configuration, so the errors during an import are the provider's. This page maps the common ones to their cause and fix. For ArkWarden Import's own messages and exit codes, see [Troubleshooting](troubleshooting.md).

## Where the errors land

When Terraform can't import a resource, or can't generate configuration it accepts, ArkWarden Import leaves that resource out and carries on with the rest. The error is kept in three places:

- **`rejected.hcl`**, in the resource's root: for each resource, a comment with the errors, then its `import` block and its generated resource. Terraform doesn't load this file, so the root plans and applies without the resource.
- **`report.json`** and **`report.md`**, in `_reports/`: under `left_out` of the root, and as a line of `failures`, `<root>: <address> left out (see rejected.hcl): ...` (see [Reading report.json](troubleshooting.md#reading-reportjson)).
- **The log**, on stderr, as the import runs. Add `--verbose` for more, and `TF_LOG=debug` for the provider's own log.

The import exits 1, or 3 with `--allow-partial`, when anything is left out. A later `--incremental` doesn't try these again, and reports them as left out (see [Resources an earlier import left out](usage.md#resources-an-earlier-import-left-out)).

### Reading an entry

```hcl
# aws_lb.web was left out:
#   Invalid combination of arguments: "subnets": conflicts with subnet_mapping
import {
  to = aws_lb.web
  id = "arn:aws:elasticloadbalancing:eu-west-2:111122223333:loadbalancer/app/web/0123456789abcdef"
}

resource "aws_lb" "web" {
  ...
}
```

The first line is the address, and the lines after it are Terraform's errors, in its words. Each error is `<summary>: <detail>`. The `id` is what the lister found, so you can check it in the cloud.

### Fixing an entry

1. Read the error, and find it below.
2. Edit the resource in `rejected.hcl` until `terraform plan` accepts it. Move its `import` block into `imports.tf`, and the resource into the configuration file of its service.
3. Run `terraform plan` in the root. It must import the resource and change nothing. `arkwarden-import verify` runs the whole [verification gate](output.md#verification-gate) again.

Or leave the resource out, and manage it where it is managed now. To keep it out of later imports, exclude it in the selection file (see [Choosing what to import](usage.md#choosing-what-to-import)).

## Errors the provider writes into the configuration

These come from `plan -generate-config-out`. ArkWarden Import repairs the ones it can (see [Repairs](output.md#repairs)); what is left is in `rejected.hcl`.

| Error | Cause | What to do |
|---|---|---|
| `Invalid combination of arguments`: `only one of ... can be specified`, or `"x": conflicts with y` | The generated resource sets two arguments that exclude each other, such as `name` and `name_prefix`, or `subnets` and `subnet_mapping`. | ArkWarden Import removes the one that is unset in effect. Where both are set, keep the one you manage by and delete the other. |
| `Invalid combination of arguments`: `one of a,b must be specified` | The cloud returned neither argument. For a secret, such as an SSM parameter's `value`, the provider never writes it. | ArkWarden Import turns a secret into a `sensitive` variable (see [Secrets](output.md#secrets)). For anything else, set one of the two. |
| `Missing required argument`: `The argument "x" is required, but no definition was found` | The cloud doesn't return the value, so the provider couldn't write it. | Add it. A value only you know, such as a master password, goes in a variable. |
| `Invalid value for ...`, or `expected x to be one of [...], got ...` | The cloud returned an empty or unusual value that the provider then refuses to take back. | ArkWarden Import turns `""` into `null` where that is safe. Otherwise set the value the resource really has. |
| `Value for unconfigurable attribute`: `Can't configure a value for "arn"` | The generated configuration holds a computed attribute. This is the AWS provider bug [below](#aws-provider-674-and-later-generate-the-whole-state). | Pin the AWS provider below 6.74, as ArkWarden Import does. |
| `Unsupported argument`, or `An argument named "x" is not expected here` | The provider you plan with is older than the one that wrote the configuration, and doesn't know the argument. | Plan with the provider the root's `.terraform.lock.hcl` pins. Run `terraform init`, not `terraform init -upgrade`. |
| `Cannot import non-existent remote object` | The resource was listed, then deleted, or lives in another region or account than the provider is set to. | Nothing to fix if it is gone: the import leaves it out, and the report lists it as excluded, with the reason that its import found no object, without failing the run. If it is not gone, check the region in `providers.tf` and the import `id`. A resource an earlier import generated that has since gone is reported as `not_in_cloud` (see [Choosing what to import](usage.md#choosing-what-to-import)). |

## Errors from the provider's own code

| Error | Cause | What to do |
|---|---|---|
| `Value Conversion Error`, `Provider produced invalid ...`, or a message that ends with `This is always a bug in the provider` | A bug in the provider's reading of that resource type. ArkWarden Import can't fix it. | See [Known provider bugs](#known-provider-bugs). |
| `panic`, or `Plugin did not respond` | The provider crashed on that resource. Only that root's Terraform stops. | Run `TF_LOG=debug terraform plan` in the root, and report the crash to the provider. Meanwhile, exclude the resource's type or ID. |
| `Unexpected Import Behaviour`, or an `unexpected format of ID` error | The ID ArkWarden Import gave for the import isn't the shape the provider expects for that type. | [Open an issue](https://github.com/arkwarden-io/arkwarden-import/issues) with the type and the message. The [catalogue](catalogue.md) fixes an ID's shape. |

An error from the provider's code can come with a resource Terraform wrote half of. The resource goes to `rejected.hcl` whole, so a failure in one resource never costs the root another.

## Known provider bugs

### AWS provider 6.74 and later generate the whole state

**Symptom.** With `hashicorp/aws` 6.74.0 or later, `plan -generate-config-out` writes every attribute of the state for the resources the SDK defines with `SchemaFunc`, such as `aws_iam_role`, `aws_s3_bucket`, `aws_security_group`, `aws_subnet` and `aws_vpc`. Terraform then rejects the configuration for each one:

```text
Error: Value for unconfigurable attribute
  Can't configure a value for "arn": its value will be decided automatically ...
Error: Conflicting configuration arguments
  "name": conflicts with name_prefix
```

**Cause.** terraform-plugin-sdk 2.41 looks the attributes up in a resource's `Schema`, which the AWS provider leaves empty for `SchemaFunc`, so it returns the state as configuration. It is [hashicorp/terraform-provider-aws#51306](https://github.com/hashicorp/terraform-provider-aws/issues/51306), open at the time of writing. Release 6.73.0 is not affected.

**What ArkWarden Import does.** It holds `hashicorp/aws` below 6.74 for now: each root pins the newest 6.73 release, with `~> 6.73.0` in `versions.tf`, and the log says so (`pinning 6.73.x: hashicorp/aws 6.74.0 and later generate configuration with every attribute of the state, which Terraform rejects`). The cap is a line of [`provider_caps.json`](https://github.com/arkwarden-io/arkwarden-import/blob/main/internal/importer/provider_caps.json), and goes when a release that imports again is out and tested. A curated module that needs 6.74 or later isn't called while the cap is on: its resources stay in the root, and the log says which.

**What to do.** Nothing, unless you loosen `versions.tf`: then the next `--regenerate` or `--incremental` may hit the bug. Keep the pin until the issue is closed.

### AzureRM provider 5.16 and later generate the resource's id

**Symptom.** With `hashicorp/azurerm` 5.16.0 or later, `plan -generate-config-out` writes the resource's `id` as an argument, and Terraform rejects the configuration of every resource:

```text
Error: Invalid or unknown key
  with azurerm_resource_group.main,
```

**Cause.** Release 5.16.0 moved to terraform-plugin-sdk 2.41, as AWS 6.74 did; release 5.15.0, on 2.40, is not affected.

**What ArkWarden Import does.** It holds `hashicorp/azurerm` below 5.16 for now: each root pins the newest 5.15 release, with `~> 5.15.0` in `versions.tf`. The cap is a line of [`provider_caps.json`](https://github.com/arkwarden-io/arkwarden-import/blob/main/internal/importer/provider_caps.json), and goes when a release that imports again is out and tested. The weekly tool versions workflow lists a cap once the provider's newest release is built with a newer terraform-plugin-sdk than the affected one, which holds for the AWS cap too.

**What to do.** Nothing, unless you loosen `versions.tf`: then the next `--regenerate` or `--incremental` may hit the bug.

### Other bugs

When a resource type fails on every import with the same message, it is likely a provider bug:

1. Search the provider's issues for the message, and for `generate-config` or `import` with the type's name.
2. If it is open, add your provider version and Terraform version to it, and leave the type out of the import until it is fixed: exclude it in the selection file.
3. If ArkWarden Import could work around it, [open an issue](https://github.com/arkwarden-io/arkwarden-import/issues) with the type, the message and the provider version. Workarounds go into the [catalogue](catalogue.md), as AWS 6.74's did into the cap above.

## Missing permissions

Terraform reads each resource during the plan, with the same credentials as the listing, but through more calls: one resource may need several `Describe`, `Get` and `List` actions. A missing one fails that resource with the cloud's denial, such as `AccessDenied`, `AuthorizationFailed` or `403 PERMISSION_DENIED`, and the resource is left out, with the denied action in the error.

- Use the [permissions templates](permissions.md): they cover what the provider reads for each type.
- Some reads are denied by design, such as `kms:Decrypt` on AWS, so an SSM `SecureString` parameter fails. See [Access denied](troubleshooting.md#access-denied).
- On Google Cloud, a `SERVICE_DISABLED` error means the API of that resource's service is off in the project. Enable it with `gcloud services enable <api> --project=<project>`, and import again with `--regenerate`.
- If the templates should grant what was denied, please [open an issue](https://github.com/arkwarden-io/arkwarden-import/issues) with the type and the message.

## Deprecated attributes

A `Warning: Argument is deprecated` in a plan isn't an error, and doesn't leave a resource out. The provider writes the configuration on its latest release, so a deprecated argument means the provider still returns it.

- ArkWarden Import's [catalogue](catalogue.md) leaves out arguments the provider has replaced, such as an S3 bucket's inline settings, which have resources of their own. Gate G4 checks that none is left (see [Verification gate](output.md#verification-gate)).
- Where a warning remains, move to the argument the message names, then check that `terraform plan` still changes nothing.
- A warning for something the catalogue could leave out is worth an [issue](https://github.com/arkwarden-io/arkwarden-import/issues), with the type, the argument and the provider version.

## A plan that isn't clean

If `terraform plan` of a root wants to change a resource after the import, the check `G3 plan` of the gate fails, and `report.json` has the changes in `details`. The usual causes are arguments the provider keeps only in state, such as `force_delete` or `apply_immediately`, and values the cloud normalises, such as the case of an enum. See [Verification gate](output.md#verification-gate) and [What stays yours](output.md#what-stays-yours). If a change looks like a bug of the provider or of ArkWarden Import, [open an issue](https://github.com/arkwarden-io/arkwarden-import/issues) with the plan's output, leaving out any secret.
