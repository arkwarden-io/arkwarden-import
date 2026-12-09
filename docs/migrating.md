# Moving from Terraformer or terracognita

Terraformer was archived in March 2026, and terracognita's last release was in May 2023. Both wrote configuration for the provider release they were built with, and a state file beside it. ArkWarden Import writes configuration for the latest provider and no state: Terraform reads each resource into your state when you apply its `import` blocks. For how the tools compare, see [ArkWarden Import and other tools](compare.md).

Whatever you have from them is a Terraform root in use, or a state file, or both. Pick the path that fits.

## Keep what you have, and add the rest

Use this when the resources they imported are working under Terraform and you only want to bring in what they missed.

1. Point `--managed-state` at their state, so nothing is imported twice:

    ```sh
    arkwarden-import discover aws --services='*' --regions=eu-west-2 \
      --managed-state='s3://my-terraform-state/prod?region=eu-west-2'
    ```

    Everything their state holds is left out of the selection file, with the state as the reason. What remains is what no state manages. `--managed-state` takes state files, directories of them, and buckets and containers (see [Choosing what to import](usage.md#choosing-what-to-import)).

2. Review `selection.yaml`, then run `arkwarden-import <provider>` with the same flags and `--selection=selection.yaml`. The new roots hold only what no state has yet.
3. Plan and apply each new root in its own directory (see [Applying the roots](output.md#applying-the-roots)).

The state needs to be in format version 4, as Terraform 0.12 and later write it. Version 3 is refused, with a hint for each source: state from Terraform 0.11 or earlier needs Terraform 0.12 run on it, such as `terraform refresh`, to write it as version 4. A `terraform.tfstate` that Terraformer wrote is version 3, and `terraform state replace-provider` writes version 4 but keeps its attributes in the old flat form, which ArkWarden Import can't read an ID from: see [Migrating from Terraformer](migrating-from-terraformer.md#keep-what-you-have-and-add-the-rest). ArkWarden Import reads each resource's type and ID, so the provider address in the state doesn't matter to it.

## Replace their output

Use this when you want configuration written for the latest provider, with references, locals and secrets as variables, in place of what they generated.

1. **Read the old state**, and leave it as it is. Don't apply their roots again from here on.
2. **Import everything into new roots**, without `--managed-state`:

    ```sh
    arkwarden-import discover aws --services='*' --regions=eu-west-2
    arkwarden-import aws --services='*' --regions=eu-west-2 --selection=selection.yaml
    ```

    Where you had reduced their output by hand, give the same limits as filters or in the selection file.
3. **Apply each new root.** The first `terraform apply` of a root records its resources in a new state. Nothing changes in the cloud.
4. **Retire the old roots**, so that no resource has two owners. Archive their state, or remove each resource from it, with `terraform state rm`, or with a `removed` block that has `destroy = false` (Terraform 1.7 and later), then apply. Never run `terraform destroy` on the old roots after this: it would delete what the new roots manage.
5. **Run `arkwarden-import verify`** on the new roots to check them again, and `arkwarden-import drift` from then on to keep them current (see [Drift](drift.md)).

## If you keep their state for now

Terraformer wrote states with provider addresses such as `registry.terraform.io/-/aws` (`-/aws` for short), which Terraform 0.13 and later don't resolve. If you carry on using that state with a current Terraform, replace the address first:

```sh
terraform state replace-provider -- -/aws registry.terraform.io/hashicorp/aws
```

Run it once for each provider the state names (`-/azurerm`, `-/google`). ArkWarden Import itself doesn't need this step for a state that Terraform wrote with the provider: it reads the state for the resources' types and IDs only, and writes none of its own.

## Differences to expect

| Terraformer or terracognita | ArkWarden Import |
|---|---|
| A file for each resource, or a compact file for each service | One file for each service in a root for each account (subscription, project) and region; see [Output](output.md) |
| `--filter`, `--resources`, `--excludes`, or `--include` and `--exclude` | `--services`, `--skip`, `--id`, `--tag`, `--where`, and a reviewed selection file; see [Usage](usage.md) |
| `terraformer plan`, then `terraformer import plan` | `arkwarden-import discover`, then `arkwarden-import <provider> --selection` |
| `--connect`: references between folders through remote state | References within and between the roots of one import, and data sources for what another root owns; see [Tidying](output.md#tidying) |
| A state written beside the code | `import` blocks, which you delete after the first apply |
| Credentials as flags (terracognita) | The cloud's own sign-in: profiles, SSO, roles and OIDC; see [AWS](aws.md), [Azure](azure.md) and [Google Cloud](google.md) |
| Secrets as the provider returned them | `sensitive` variables without defaults; see [Secrets](output.md#secrets) |
| Providers other than AWS, Azure and Google Cloud | Not covered |
