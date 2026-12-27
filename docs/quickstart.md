# Quickstart

This page takes you from nothing to Terraform roots for a few resources you already have, in five steps: check your credentials, list, choose, import and plan. ArkWarden Import only reads the cloud. Nothing changes until you apply, and then only the state.

Some terms are used from the start: *root* (one directory of Terraform files with its own state), *selection file*, and *verification gate*. The [glossary](glossary.md) defines them.

## Before you start

You need:

1. ArkWarden Import for your cloud ([Install](install.md)). Check it with `arkwarden-import version`.
2. Credentials that can read the resources. For a trial, a read-only role is enough; [Permissions](permissions.md) has the least-privilege templates.
3. Terraform 1.5 or later, or OpenTofu 1.6 or later (`--engine=tofu`). If neither is on `PATH`, ArkWarden Import downloads Terraform 1.17 (OpenTofu 1.13) and checks its signature. See [Terraform or OpenTofu](terraform-or-opentofu.md).

Work in an empty directory. `discover` writes `selection.yaml` there, and the import writes an `infrastructure/` directory beside it.

### Check your credentials

`--check` does not test credentials, so check them yourself first. If the check fails, the import will fail the same way, with a longer message ([Troubleshooting](troubleshooting.md#nothing-runs-exit-2)).

=== "AWS"

    ```sh
    export AWS_PROFILE=prod
    aws sts get-caller-identity
    ```

    You should see the account and the role or user you expect:

    ```json
    {
        "UserId": "AROAEXAMPLE:you@example.com",
        "Account": "123456789012",
        "Arn": "arn:aws:sts::123456789012:assumed-role/arkwarden-import-readonly/you@example.com"
    }
    ```

    For a role in another account, put a block like this in `~/.aws/config`, then use `--profile arkwarden-import` or `AWS_PROFILE=arkwarden-import`:

    ```ini
    [profile arkwarden-import]
    role_arn = arn:aws:iam::123456789012:role/arkwarden-import-readonly
    source_profile = default
    region = eu-west-2
    ```

=== "Azure"

    ```sh
    az login
    export ARM_SUBSCRIPTION_ID=<subscription ID>
    az account show --query '{subscription:id, user:user.name}'
    ```

    You should see your subscription ID and your user. The identity needs the Reader role on the subscription.

=== "Google Cloud"

    ```sh
    gcloud auth application-default login
    gcloud auth application-default print-access-token > /dev/null && echo credentials ok
    ```

    You should see `credentials ok`. The identity needs `roles/viewer`, `roles/iam.securityReviewer` and `roles/cloudasset.viewer` on the project, and the Cloud Asset API must be enabled ([Google Cloud](google.md#permissions)).

## 1. List what is there

`discover` lists a cloud's resources into a selection file, without importing anything. Name the services to list with `--services`. The names are ArkWarden Import's own, not the cloud's. For example, EC2 instances are `ec2_instance`, not `ec2`.

=== "AWS"

    ```sh
    arkwarden-import discover aws --services=vpc,subnet,sg,s3 --regions=eu-west-2
    ```

=== "Azure"

    ```sh
    arkwarden-import discover azure --services=resource_graph --resource-group=<resource group>
    ```

    `resource_graph` lists everything Azure Resource Graph knows in the resource group, in one query. Leave out `--resource-group` for the whole subscription.

=== "Google Cloud"

    ```sh
    arkwarden-import discover google --services='*' --projects=<project ID> --regions=global,europe-west2
    ```

    Quote the `*`, or your shell may expand it. `global` holds what belongs to no region, such as networks and service accounts.

Some service names you will want:

| You want | AWS service | Notes |
|---|---|---|
| VPCs, subnets, security groups | `vpc`, `subnet`, `sg` | |
| EC2 instances | `ec2_instance` | `ec2` is not a service name |
| S3 buckets | `s3` | |
| RDS databases | `rds` | |
| Lambda functions | `lambda` | |
| EKS clusters | `eks` | |
| IAM roles, users and policies | `iam` | |
| Everything | `'*'` | Leaves out the opt-in services |

`arkwarden-import services <aws|azure|google>` prints every service name, and the [services reference](reference/services.md) lists the Terraform types each one covers.

`discover` writes two things:

- `selection.yaml` in the current directory.
- A saved copy of what it listed in `infrastructure/.arkwarden-import/`. This holds every resource's attributes, so treat it like state. The import writes a `.gitignore` into `infrastructure/` that leaves it out of version control, but `discover` alone does not, so don't commit `infrastructure/` before the first import. `selection.yaml` holds account and resource IDs, so commit it only where that is fine.

On a small account this takes seconds. [Performance](performance.md) has numbers for large ones.

To stop here, as an audit of what in the account isn't under Terraform yet, add `--managed-state` with your existing state and read the selection file. See [Audit](audit.md).

## 2. Choose what to import

`selection.yaml` lists each resource with `include: true` or `include: false`. By default `discover` leaves out what the cloud creates on its own, such as default VPCs, and what another tool manages, such as CloudFormation stacks. It says why in `reason`. This is a real excerpt from a test run against an AWS emulator (IDs differ in your account):

```yaml
version: 1
defaults:
  include: true
resources:
  - type: aws_vpc
    id: vpc-2b16256b
    name: vpc-2b16256b
    scope: aws/000000000000/us-east-1
    service: vpc
    tags:
      Name: main
      Project: demo
    include: true
  - type: aws_vpc
    id: vpc-fb39587624bc3ffaa
    name: vpc-fb39587624bc3ffaa
    scope: aws/000000000000/us-east-1
    service: vpc
    include: false
    reason: default VPC, which AWS creates in every region
```

To change a decision, edit `include`. Running `discover` again later adds `new: true` to resources it has not seen before, so you can review just those.

In a terminal, `discover` opens a picker on the file. `--pick=false` skips it, and you can open it again with:

```sh
arkwarden-import pick --selection selection.yaml
```

The picker needs a terminal. In CI, or over a plain pipe, edit the file instead.

Two options narrow or shape what you import:

- **One application:** `discover --app <ID, ARN or tag:key=value>` includes that resource and everything it refers to, and leaves out the rest (see [By application](usage.md#choosing-what-to-import)).
- **An existing Terraform repository's style:** `--match <dir>`, on the provider command in step 3, gives the roots the versions, file layout and labels of your repository, where it settles them (see [Matching an existing repository](usage.md#matching-an-existing-repository)).

## 3. Import

Run the provider command (`arkwarden-import aws`, `azure` or `google`) with the same flags as `discover`, and the selection:

=== "AWS"

    ```sh
    arkwarden-import aws --services=vpc,subnet,sg,s3 --regions=eu-west-2 --selection=selection.yaml
    ```

    Roots go to `infrastructure/aws/<account ID>/<region>/`, for example `infrastructure/aws/123456789012/eu-west-2/`.

=== "Azure"

    ```sh
    arkwarden-import azure --services=resource_graph --resource-group=<resource group> --selection=selection.yaml
    ```

    Roots go to `infrastructure/azure/<subscription ID>/<resource group>/`, or `.../<subscription ID>/all/` for the whole subscription. Azure roots are per resource group, not per region.

=== "Google Cloud"

    ```sh
    arkwarden-import google --services='*' --projects=<project ID> --regions=global,europe-west2 --selection=selection.yaml
    ```

    Roots go to `infrastructure/google/<project ID>/<region>/`, so `.../global/` and `.../europe-west2/` here.

The first import downloads the Terraform providers into a shared cache (the AWS provider alone is about 700 MB) and can take several minutes. Later runs reuse it.

For each root, ArkWarden Import:

1. writes an `import` block for each resource;
2. has Terraform generate the configuration;
3. tidies it: references instead of IDs, shared tags as a local, and clusters of resources as module calls (AWS and Google Cloud; no Azure module is called yet);
4. keeps each tidying step only if a new plan shows no extra changes;
5. runs the verification gate, eight checks listed in [Output](output.md#verification-gate).

The log ends with a line like `imported 9 of 13 resources; report in infrastructure/_reports/report.md`. The report summarises the run. Each root's `README.md` lists what is left to do.

An import on a real account can exit with 1 because Terraform could not import a few resources. Those go to the root's `rejected.hcl`, and the rest is imported. [Provider errors](provider-errors.md) explains what to do, and [Troubleshooting](troubleshooting.md#exit-codes) lists the exit codes.

## 4. Plan and apply

There is no state to create first: the first `terraform apply` writes it. Without a backend, Terraform keeps state in `terraform.tfstate` in the root's directory. To use a remote backend, set one in a [configuration file](configuration.md) before importing, and each root gets a `backend.tf`.

If the root has a `variables.tf`, it has secret variables. Set them before planning, with `TF_VAR_<name>`, as the root's README says. ArkWarden Import never writes a secret value.

=== "AWS"

    ```sh
    cd infrastructure/aws/<account ID>/eu-west-2
    terraform init
    terraform plan
    ```

    This is a real plan from the test run, shortened:

    ```text
    Terraform will perform the following actions:

      # aws_subnet.main will be imported
        resource "aws_subnet" "main" {
            ...
        }

      # aws_vpc.main will be imported
        resource "aws_vpc" "main" {
            ...
        }

    Plan: 9 to import, 0 to add, 0 to change, 0 to destroy.
    ```

=== "Azure"

    ```sh
    cd infrastructure/azure/<subscription ID>/<resource group>
    terraform init
    terraform plan
    ```

    Illustrative, not from a real run:

    ```text
    Terraform will perform the following actions:

      # azurerm_virtual_network.main will be imported
        resource "azurerm_virtual_network" "main" {
            ...
        }

    Plan: 3 to import, 0 to add, 0 to change, 0 to destroy.
    ```

=== "Google Cloud"

    ```sh
    cd infrastructure/google/<project ID>/europe-west2
    terraform init
    terraform plan
    ```

    Illustrative, not from a real run:

    ```text
    Terraform will perform the following actions:

      # google_storage_bucket.logs will be imported
        resource "google_storage_bucket" "logs" {
            ...
        }

    Plan: 2 to import, 0 to add, 0 to change, 0 to destroy.
    ```

What you want to see is only `will be imported`, ending in `N to import, 0 to add, 0 to change, 0 to destroy`. The root's README can list a few exceptions: updates to arguments the provider keeps only in state. If the plan shows anything to add, change or destroy that the README does not explain, stop and read the root's README. Do not apply.

When the plan is right, apply it. It records the resources in the state and changes no value in the cloud. On Google Cloud, the provider also updates each labelled resource to the labels it already has, so apply with credentials that may update those resources, not the read-only role (see [Applying the roots](output.md#applying-the-roots)):

```sh
terraform apply
```

The last line, from the test run, is `Apply complete! Resources: 9 imported, 0 added, 0 changed, 0 destroyed.` A plan after it says `No changes.`

If you want ArkWarden Import to check the root again, after your own edits for example, run `arkwarden-import verify` now, before the next step.

Then delete `imports.tf`: the resources are in the state. If you leave it, nothing breaks, because Terraform ignores an import block for an address that is already in state. Deleting it keeps the root tidy, and changes how a later `--incremental` import learns what the root has (see step 5). [Applying the roots](output.md#applying-the-roots) covers secrets, resources already in another state, and `rejected.hcl`. On Windows, see [PowerShell equivalents](windows.md).

Once `imports.tf` is gone, `verify` fails for the root: it plans without the state, so it plans to create every resource. That says nothing about your cloud. Check an applied root with `terraform plan`, or with [`arkwarden-import drift`](drift.md).

## 5. Keep it up to date

When new resources appear, run `discover` again, review what it marks `new`, and add them with `--incremental`. After you delete `imports.tf`, pass `--managed-state` too. The import blocks that told it what each root has are gone, so it needs the state to know:

=== "AWS"

    ```sh
    arkwarden-import discover aws --services=vpc,subnet,sg,s3 --regions=eu-west-2
    arkwarden-import aws --services=vpc,subnet,sg,s3 --regions=eu-west-2 --selection=selection.yaml \
      --incremental --managed-state=infrastructure
    ```

=== "Azure"

    ```sh
    arkwarden-import discover azure --services=resource_graph --resource-group=<resource group>
    arkwarden-import azure --services=resource_graph --resource-group=<resource group> --selection=selection.yaml \
      --incremental --managed-state=infrastructure
    ```

=== "Google Cloud"

    ```sh
    arkwarden-import discover google --services='*' --projects=<project ID> --regions=global,europe-west2
    arkwarden-import google --services='*' --projects=<project ID> --regions=global,europe-west2 --selection=selection.yaml \
      --incremental --managed-state=infrastructure
    ```

`--managed-state` takes the state files under a directory, as here with local state, or `backend` for the backend of the configuration file. See [Day to day](usage.md#day-to-day).

## If something fails

- The run stops at once with a short message: see [Nothing runs (exit 2)](troubleshooting.md#nothing-runs-exit-2).
- Some resources are left out: see [Provider errors](provider-errors.md).
- `terraform plan` says a resource is already managed, or you applied twice: see [State already has it](troubleshooting.md#the-state-already-has-the-resource).
- More questions: the [FAQ](faq.md).

## Next

- [Usage](usage.md): selection rules, filters, incremental imports, roots per environment.
- [Output](output.md): what each root holds, and what the verification gate checks.
- [Modules](modules.md): the curated modules, and your own.
- [Coverage and limits](limits.md): what is and is not imported.
- Each cloud's page: [AWS](aws.md), [Azure](azure.md), [Google Cloud](google.md).
- [GitHub Action](https://github.com/arkwarden-io/arkwarden-import/blob/main/action/README.md): run the import in CI. Optionally, it can [hand its pull request to an ArkWarden Refactor workflow](adopting.md#hand-off-to-arkwarden-refactor-opt-in), a separate product.
