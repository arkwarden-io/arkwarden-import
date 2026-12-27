# FAQ

## Does it change my cloud?

No. It reads the cloud and writes files. `terraform apply` on a generated root records the resources in your state and changes no value in the cloud (on Google Cloud, the provider sends an update of each labelled resource to the labels it already has: see [Applying the roots](output.md#applying-the-roots)). To check its own work, ArkWarden Import applies an import-only plan to a private state file in a temporary directory, then deletes it.

## Does it need Terraform installed?

No. If there is no Terraform 1.5 or later on `PATH`, it downloads the newest 1.17 release and checks its signature. For OpenTofu (`--engine=tofu`) it downloads 1.13. See [Terraform or OpenTofu](terraform-or-opentofu.md).

## Why does the plan say "to import"?

Because that is what it does. Each root has an `import` block for every resource, and the first plan and apply bring the resources into the state. A good plan ends with `Plan: N to import, 0 to add, 0 to change, 0 to destroy.` The [Quickstart](quickstart.md#4-plan-and-apply) shows one.

## Why is my resource missing?

Check these, in order:

1. Is its service in `--services`? The names are ArkWarden Import's own (`ec2_instance`, not `ec2`). `arkwarden-import services <provider>` lists them. Opt-in services must be named.
2. Is it in `selection.yaml` with `include: false`? The `reason` says why. The default selection leaves out what the cloud creates itself, and what CloudFormation or another tool manages.
3. Is it in the report under "Left out" or "Not importable"? Terraform may have rejected it: look in the root's `rejected.hcl` ([Provider errors](provider-errors.md)).
4. Is its type covered at all? See [Coverage and limits](limits.md).

## Can I import only one VPC?

Yes. Use `--all` with `--id`, such as `--id=vpc=vpc-0a1b2c3d`, or set `include: false` on everything else in `selection.yaml`. See [Filtering](usage.md#filtering).

## Can I use it with state I already have?

Yes. Pass `--managed-state` with that state (a file, a directory, `s3://`, `gs://`, an Azure Blob URL or `tfc://`). Resources in it are left out, so nothing ends up in two states. With `discover`, the same flag gives you an [audit](audit.md).

## Why is the AWS provider pinned to 6.73?

AWS provider 6.74.0 and later generate configuration that Terraform rejects, so each root pins the 6.73 patch releases (`~> 6.73.0`) for now. Azure is held below 5.16.0 for the same reason (`~> 5.15.0`). See [Provider errors](provider-errors.md). The pin goes up when a release that imports again is out.

## Do I have to delete `imports.tf`?

Not for Terraform: it ignores an import block for an address already in state. Delete it to keep the root tidy. A later `--incremental` then needs `--managed-state` to know what the root has. See [Troubleshooting](troubleshooting.md#the-state-already-has-the-resource).

## What does exit code 1 mean?

Something could not be imported, or a check of the gate failed. The roots that did import are fine. Look in `infrastructure/_reports/report.md`. Exit 2 means the run could not start. The full list is in [Exit codes](troubleshooting.md#exit-codes).

## How do I update the roots after upgrading ArkWarden Import?

A newer release never changes roots that are in use. To generate them again, run the provider command with `--regenerate`. It writes `moved` blocks where addresses change, and tells you which root to apply first. See [Usage](usage.md#choosing-what-to-import). To move a root to a newer provider release, run `terraform init -upgrade` and plan, or regenerate.

## Is `selection.yaml` safe to commit?

It holds account, subscription or project IDs, resource IDs and names, and tags. Whether that is safe is for you to decide. The saved listing in `infrastructure/.arkwarden-import/` holds every resource's attributes and is as sensitive as state: the `.gitignore` the import writes leaves it out (`discover` alone does not write one, so don't commit `infrastructure/` before the first import). Never commit state or `.tfvars` files.

## Does it send my data anywhere?

No. There is no telemetry. A run connects only to your cloud's APIs, the Terraform registries, the state you point it at, and the release sites when it downloads Terraform. The GitHub Action sends the run's export documents to a control plane only if you set `control-plane-url`. See [Privacy](privacy.md).

## Can I run it on a schedule?

Yes. The [GitHub Action](https://github.com/arkwarden-io/arkwarden-import/blob/main/action/README.md) runs imports and can open a pull request, and [GitLab CI and Azure Pipelines](ci.md) have templates. Commit a reviewed `selection.yaml` first (run `discover` once, or use the Action's `discover` input), because the scheduled run imports only what the file includes.
