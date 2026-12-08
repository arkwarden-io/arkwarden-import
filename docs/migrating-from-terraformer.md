# Migrating from Terraformer

[Terraformer](https://github.com/GoogleCloudPlatform/terraformer) is archived. This page is for engineers who used it and want a maintained replacement for AWS, Azure or Google Cloud. It maps Terraformer's commands and flags to ArkWarden Import's, says what changes, says where Terraformer covers more, and shows how to move existing Terraformer output.

ArkWarden Import is a separate project, and is not affiliated with Terraformer. The facts about Terraformer below come from its repository, and were checked on 7 December 2026. For the other importers, see [ArkWarden Import and other tools](compare.md). For terracognita, and the shorter state steps, see [Moving from Terraformer or terracognita](migrating.md).

## Terraformer's status

- The repository is archived and read-only. Its README says: "As of March 16, 2026, this repository has been archived. It is now read-only, and no further updates, security patches, or support will be provided."
- The last release is 0.8.30, from 26 March 2025.
- It supports 44 providers, from AWS, Azure and Google Cloud to Kubernetes, OpenStack and many SaaS services.

The code is read-only, so a change in a provider or a cloud that breaks Terraformer can't be fixed in that repository.

## Commands and flags

A Terraformer run is one step, `terraformer import <provider>`. ArkWarden Import splits it in two. `discover` lists the resources into a selection file, which you review. `arkwarden-import <provider>` then writes the configuration for what the file includes. `--all` in place of `--selection` imports everything the default selection includes, with no file.

| Terraformer | ArkWarden Import | Notes |
|---|---|---|
| `terraformer import <provider>` | `arkwarden-import discover <provider>`, then `arkwarden-import <provider> --selection selection.yaml` | Give both commands the same flags. See [Choosing what to import](usage.md#choosing-what-to-import) |
| `terraformer plan`, then `terraformer import plan plan.json` | `arkwarden-import discover <provider>`, then the import with `--selection`, as in the first row | `selection.yaml` is the reviewed list, as `plan.json` was. `arkwarden-import pick --selection selection.yaml` opens a terminal picker on it |
| `terraformer import <provider> list` | `arkwarden-import services <provider>` | The [services reference](reference/services.md) gives the Terraform types of each service |
| `--resources` (`-r`), `--resources="*"` | `--services` (`-s`), `--services='*'` | The names differ, so check them with `services` |
| `--excludes` (`-x`) | `--skip` | Leaves services out of `--services`, also those `*` names |
| `--regions` | `--regions` | AWS and Google Cloud. Azure has no regions flag |
| `--profile` | `--profile` | AWS only |
| `--filter=vpc=id1:id2` | `--id=vpc=id1,id2` | The type is the Terraform type without the provider's prefix. IDs are separated by commas. An `--id` narrows its own type only |
| `--filter` by field or tag, such as `Name=tags.Abc` | `--tag Abc`, `--tag Abc=value`, `--where path=value` | Where the service's lister supports it. The selection file also decides, resource by resource |
| `--path-pattern` (`-p`), default `{output}/{provider}/{service}/` | `--layout`, default `{out}/{provider}/{account}/{region}/` | Placeholders: `{out}`, `{provider}`, `{account}`, `{region}`, `{service}`, `{env}`. A layout starts with `{out}/`. See [Layout](output.md#layout) |
| `--path-output` (`-o`), default `generated` | `--out` (`-o`), default `infrastructure` | |
| `--output` (`-O`), `hcl` or `json` | None | This flag sets the file format in Terraformer, not the directory. ArkWarden Import writes HCL only. `--format json` prints the import report as JSON |
| `--compact` (`-C`) | None needed | Terraformer wrote a file for each resource unless you asked for `resources.tf`. ArkWarden Import writes a file for each service in each root, such as `network.tf` and `s3.tf` |
| `--connect` (`-c`), default on | Always on | Resources refer to each other, as `aws_vpc.main.id`. A resource another root owns is read through a data source. See [Tidying](output.md#tidying) |
| `--state`, `--bucket` | `backend` in the [configuration file](configuration.md) | ArkWarden Import writes no state. The `backend` setting writes a `backend.tf` in each root: `s3`, `azurerm` or `gcs` |
| `--verbose` (`-v`) | `--verbose` (`-v`) | |
| `--retry-number`, `--retry-sleep-ms` | None | `--rate-limit` caps requests a second to each cloud API. `--list-timeout` and `--engine-timeout` bound the listing and Terraform |
| `--no-sort` (`-S`) | None | |
| The Terraform provider plugin, installed by hand | Nothing to install | ArkWarden Import runs the Terraform or OpenTofu you have, or downloads Terraform, and `terraform init` fetches the provider |

### Azure

| Terraformer | ArkWarden Import | Notes |
|---|---|---|
| `--resource-group` (`-R`) | `--resource-group` (`-g`) | Several groups, repeated or comma-separated. Without it, the whole subscription |
| `ARM_SUBSCRIPTION_ID` | `ARM_SUBSCRIPTION_ID` | `--subscriptions` takes several, `--management-group` takes a group's subscriptions |
| `-r resource_group,virtual_network,...` | `--services=resource_graph` | Resource Graph lists the types in one query. `--services='*'` also lists role assignments, management locks and the Defender for Cloud contact and pricing. See [Azure](azure.md) |

### Google Cloud

| Terraformer | ArkWarden Import | Notes |
|---|---|---|
| `--projects` | `--projects` | `--folders` and `--organization` name the projects of a folder or an organization |
| `--regions` (`-z`), default `global` | `--regions`, default `global` | |
| `--provider-type beta` | `--beta` | Generates configuration for the `google-beta` provider |
| `-r gcs,forwardingRules,...` | `--services=cloud_asset` | Cloud Asset Inventory lists most of a project. `iam`, `dns`, `cloudsql` and `schedulerJobs` list what it doesn't. See [Google Cloud](google.md) |
| `GOOGLE_APPLICATION_CREDENTIALS` | `GOOGLE_APPLICATION_CREDENTIALS` | ArkWarden Import uses Application Default Credentials |

### The same import, in both tools

=== "AWS"

    ```sh
    terraformer import aws --resources=vpc,subnet,sg,s3 --regions=eu-west-2 \
      --profile=prod --filter=vpc=vpc-0a1b2c3d

    arkwarden-import discover aws --services=vpc,subnet,sg,s3 --regions=eu-west-2 \
      --profile prod --id=vpc=vpc-0a1b2c3d
    arkwarden-import aws --services=vpc,subnet,sg,s3 --regions=eu-west-2 \
      --profile prod --id=vpc=vpc-0a1b2c3d --selection=selection.yaml
    ```

=== "Azure"

    ```sh
    terraformer import azure -r resource_group,virtual_network -R web

    arkwarden-import discover azure --services=resource_graph --resource-group=web
    arkwarden-import azure --services=resource_graph --resource-group=web \
      --selection=selection.yaml
    ```

=== "Google Cloud"

    ```sh
    terraformer import google --resources=gcs,networks --projects=my-project \
      --regions=europe-west1

    arkwarden-import discover google --services=cloud_asset --projects=my-project \
      --regions=europe-west1
    arkwarden-import google --services=cloud_asset --projects=my-project \
      --regions=europe-west1 --selection=selection.yaml
    ```

On Azure and Google Cloud these are not the same set of resources. Terraformer's `-r resource_group,virtual_network` and `--resources=gcs,networks` name some types. `resource_graph` and `cloud_asset` list every type they can in the resource group or project, so narrow the result in the selection file or the picker.

`arkwarden-import <provider> --help` lists every flag. The [command-line reference](reference/cli.md) has them all.

## What changes

| | Terraformer | ArkWarden Import |
|---|---|---|
| Who writes the configuration | Terraformer. It lists the resources, has the provider refresh them, and writes HCL from the refreshed state with its own code. It is built on the Terraform 0.12 libraries (`github.com/hashicorp/terraform v0.12.31` in its `go.mod`), and its README documents Terraform 0.13 support | Terraform or OpenTofu. ArkWarden Import writes an `import` block for each resource, and the engine's `plan -generate-config-out` writes the configuration with the provider you have. ArkWarden Import then tidies it |
| Provider release | The plugin you install by hand. Its README lists minimum versions, such as AWS provider above 2.25.0 | The newest minor release of the provider, pinned with `~>` in `versions.tf`. A cap is applied where a newer release can't import, and the report says so |
| State | Writes a `terraform.tfstate` beside each service's code, in state format version 3, or uploads it to a Google Cloud Storage bucket with `--state=bucket` | Writes no state. Terraform reads each resource into the state of the root when you apply its `import` blocks. You delete `imports.tf` afterwards |
| Links between folders | `terraform_remote_state` data sources, from `--connect` | References within a root. Data sources, or variables with the value as default, for what another root owns |
| Resource names | A `tfer--` prefix, and a hex code such as `-002E-` for each character that isn't a letter, digit, underscore or dash | Names taken from the cloud name, unique within a root. See [Resource labels](output.md#resource-labels) |
| Checking the output | Its README describes no check, and its code runs no `terraform plan` on what it wrote. You run it yourself | A [verification gate](output.md#verification-gate) runs on every root: format, validate, a plan that imports every resource and changes nothing else, standards, scanners, secrets, determinism. The report records the results |
| Secrets | Its README describes no handling of secrets | A secret value never reaches a file. It becomes a `sensitive` variable without a default. See [Secrets](output.md#secrets) |
| OpenTofu | Its README and code don't mention OpenTofu | `--engine=tofu` runs OpenTofu 1.6 or later. Terraform 1.5 or later is the default |
| Running again | Its README describes no way to add to output that is in use | `--incremental` adds what is new to the roots in use and changes nothing they have. `--resume` finishes a run that failed. `--regenerate` generates again, with `moved` blocks. `arkwarden-import drift` finds what changed in the cloud since you applied |

Some of these need a word more.

- **No state to upgrade.** Terraformer's state is in a format Terraform 0.12 and its libraries wrote. Moving it to a current Terraform takes steps such as `terraform state replace-provider`, which Terraformer's README gives. ArkWarden Import has no such step, because it writes none.
- **Apply records, and changes nothing.** `terraform plan` on a new root shows the imports and no other change. `terraform apply` records the resources in the state. The one exception is Google Cloud, where the provider updates each labelled resource to the labels it already has. See [Applying the roots](output.md#applying-the-roots).
- **Review comes first.** `discover` leaves out what the cloud creates itself and what another tool manages, each with its reason. Terraformer imported what you named.

## Where Terraformer covers more

ArkWarden Import covers AWS, Azure and Google Cloud, and nothing else. If you used Terraformer for any of these, ArkWarden Import doesn't replace it:

- **Other providers.** Alibaba Cloud, IBM Cloud, DigitalOcean, Linode, OpenStack, Vultr, Kubernetes, GitHub, GitLab, Datadog, Okta, Auth0, Cloudflare, Keycloak, Vault, Grafana and the rest of Terraformer's 44.
- **Microsoft Entra ID and Azure DevOps.** Terraformer has providers for `azuread` and Azure DevOps. ArkWarden Import covers neither.

On the three clouds, the picture is mixed. On 7 December 2026, the Terraform types named on Terraformer's `docs/aws.md`, `azure.md` and `gcp.md` pages were compared with the types ArkWarden Import has a lister or a mapping for.

| Cloud | Types on Terraformer's page | Of those, with no lister or mapping in ArkWarden Import |
|---|---|---|
| AWS | 233 | 11: the nine `aws_opsworks_*` types, `aws_db_cluster` and `aws_qldb_ledger`. The current AWS provider (6.75.0) has no OpsWorks types and no `aws_db_cluster`, but still has `aws_qldb_ledger` |
| Azure | 140 | 25: the MariaDB, single-server MySQL and PostgreSQL, and `azurerm_sql_*` types, and `azurerm_app_service`, `azurerm_network_packet_capture` and `azurerm_data_factory_integration_runtime_managed`. The current azurerm provider (5.15.0) has none of the 25 |
| Google Cloud | 84 | 9: the bucket ACL, default object ACL, notification and authoritative IAM types (`google_storage_bucket_acl`, `google_storage_default_object_acl`, `google_storage_notification`, `google_storage_bucket_iam_binding`, `google_storage_bucket_iam_policy`), `google_monitoring_group`, the two SSL certificate types (`google_compute_managed_ssl_certificate`, `google_compute_region_ssl_certificate`) and `google_compute_region_instance_group`, which the current Google provider (8.12.0) no longer has. See [Types that aren't listed](google.md#types-that-arent-listed) |

ArkWarden Import imports types Terraformer's pages don't list too. Its [services reference](reference/services.md) names 302 AWS types. For any type you rely on, run `arkwarden-import services <provider>` and read the [services reference](reference/services.md) and the [catalogue](catalogue.md). A type no service lists can sometimes be listed through Terraform's own list resources (see [Listing through Terraform](usage.md#listing-through-terraform)).

A type on both lists can still differ in what is read with it. These are counts of names, not a test of either tool.

## Moving existing Terraformer output

Look at what you have first. Terraformer wrote a directory for each service, with `.tf` files and a `terraform.tfstate`, under `generated/` unless you set `--path-output`. There are two cases.

- **You applied or kept it.** The code is in use, and the resources are in a state in your backend. Go to [Keep what you have, and add the rest](#keep-what-you-have-and-add-the-rest), or to [Replace the output](#replace-the-output).
- **You only generated it.** Nothing manages the resources, and the files are a draft. Delete them, or leave them unused, and run an ordinary import. See the [Quickstart](quickstart.md).

### Keep what you have, and add the rest

Use `--managed-state` so that what Terraform manages is not imported twice. Point it at the state your roots use:

```sh
arkwarden-import discover aws --services='*' --regions=eu-west-2 \
  --managed-state='s3://my-terraform-state/prod?region=eu-west-2'
```

Everything the state holds is left out of `selection.yaml`, with the state as the reason. Review the file, then import with the same flags and `--selection=selection.yaml`. The new roots hold only what no state has. Plan and apply each in its own directory, and delete its `imports.tf`.

`--managed-state` takes state files, directories of them, `s3://`, `gs://` and `https://<account>.blob.core.windows.net/...` locations, `tfc://` workspaces of HCP Terraform, and `backend`. See [Choosing what to import](usage.md#choosing-what-to-import) and [Adopting into an existing state](adopting.md).

!!! warning "Terraformer's own state files are not read as they are"
    Terraformer writes `terraform.tfstate` in state format version 3. `--managed-state` reads version 4 and refuses version 3. The error says what to do: import without `--managed-state`, or point it at state Terraform wrote for the resources.

    `terraform state replace-provider`, which Terraformer's README gives for Terraform 0.13 and later, writes version 4 but keeps each resource's old flat attributes, under the key `attributes_flat`. ArkWarden Import reads a resource's ID from `attributes`, so it finds no ID in those, and such a state leaves nothing out. This was checked on a one-resource state with Terraform 1.16.6.

    A state that Terraform has written for the resource with its provider holds `attributes`, and works. Check it: after `discover`, a resource you know is in the state should be left out, with the state as the reason. If it is still included, the state didn't match. Use [Replace the output](#replace-the-output) instead, which doesn't read the old state.

### Replace the output

Use this when you want configuration for the latest provider in place of what Terraformer generated, or when the old state can't be read.

1. **Leave the old roots and state as they are.** Don't apply them again from here on.
2. **Import everything into new roots**, without `--managed-state`:

    ```sh
    arkwarden-import discover aws --services='*' --regions=eu-west-2
    arkwarden-import aws --services='*' --regions=eu-west-2 --selection=selection.yaml
    ```

    Where you had reduced Terraformer's output by hand, give the same limits as `--id`, `--tag` or `--where`, or in the selection file.
3. **Apply each new root.** The first `terraform apply` records its resources in a new state. It changes nothing in the cloud, but for the Google Cloud label update in [Applying the roots](output.md#applying-the-roots).
4. **Retire the old roots**, so that no resource has two owners. Archive their state, or remove each resource from it with `terraform state rm`, or with a `removed` block that has `destroy = false` (Terraform 1.7 and later). Never run `terraform destroy` on the old roots after this. It would delete what the new roots manage.
5. **Check the new roots.** `arkwarden-import verify` runs the gate again. `arkwarden-import drift` shows what changes in the cloud from then on, and `--incremental` adds new resources. See [Drift](drift.md).

Resource names change, because Terraformer's `tfer--` names aren't used. Anything that refers to an old address, such as another root's `terraform_remote_state` outputs, needs updating to the new one.

## What next

- [Quickstart](quickstart.md) for a first import.
- [Permissions](permissions.md) for the read-only access each cloud needs. Terraformer asks for read-only access too.
- [Output](output.md) for what each root holds, and [Troubleshooting](troubleshooting.md) when a run fails.
