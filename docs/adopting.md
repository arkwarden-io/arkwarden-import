# Adopting into an existing state

You already run Terraform, and part of your estate was made by hand or by another tool. This page shows how to bring that part under Terraform without importing what you manage twice, and what to do about state.

ArkWarden Import never writes into a state. It writes `import` blocks and configuration, and Terraform brings each resource into the state of the root you apply it in. So you choose where each resource's state lives, and there is no state to merge.

## 1. See what is not managed

Point `--managed-state` at the state your roots keep, and run `discover`:

=== "AWS"

    ```sh
    arkwarden-import discover aws --services='*' --regions=eu-west-2 \
      --managed-state='s3://my-terraform-state/prod?region=eu-west-2'
    ```

=== "Azure"

    ```sh
    arkwarden-import discover azure --services=resource_graph \
      --managed-state=https://<storage account>.blob.core.windows.net/tfstate/
    ```

=== "Google Cloud"

    ```sh
    arkwarden-import discover google --services='*' --projects=<project ID> \
      --managed-state=gs://my-terraform-state/prod
    ```

Every resource a state holds is left out of the selection file, with the state as the reason, so what is included is what nothing manages. State kept in an HCP Terraform or Terraform Enterprise workspace (`tfc://`), a bucket, a container, a directory or a single file all work (see [Choosing what to import](usage.md#choosing-what-to-import)). Reading a state needs access to where it is kept, which the read-only [permission templates](permissions.md) deny on purpose. The [Audit](audit.md) page shows the access to grant.

## 2. Import what is left

Review `selection.yaml`, then import with the same flags and the same `--managed-state`:

```sh
arkwarden-import aws --services='*' --regions=eu-west-2 \
  --selection=selection.yaml --managed-state='s3://my-terraform-state/prod?region=eu-west-2'
```

The new roots hold only resources no state has. Plan and apply each root (see [Applying the roots](output.md#applying-the-roots)), then delete its `imports.tf`.

## 3. Choose where the state lives

| You want | Do this |
|---|---|
| New resources in state of their own | Nothing more. Give the new roots a `backend` in the [configuration file](configuration.md), so that each root's state key is its own; `arkwarden-import bootstrap` can write the storage. This keeps new roots independent of the old ones, and is the usual choice. |
| New resources in a root you already have | Copy `imports.tf`, the service files the resources are in, and any `locals.tf`, `variables.tf` and `data.tf` they use into that root, and merge `providers.tf` by hand. Then run `terraform plan`: it must show the imports and no other change. Names in a root must be unique, so rename a clash before you copy. This is the manual path; ArkWarden Import doesn't merge for you. |
| More resources, later, in roots ArkWarden Import wrote | Run the import again with `--incremental`, and with `--managed-state=backend` once you have deleted `imports.tf`, so the import knows what each root has. It adds the new resources to the roots without changing what they hold, and gives them names no resource of the root has. |

## Names and what stays as it is

- A resource's label comes from its cloud name, and is unique in its root. A resource you import later never takes a label that another resource of the root has, and never renames one.
- Adding with `--incremental` leaves what a root has as it is: the files, the state and the lock file. A newer ArkWarden Import never upgrades a root in use (see [Choosing what to import](usage.md#choosing-what-to-import)).
- A resource that is in two states has two owners, and each plan may try to change it. `--managed-state` prevents it for what it can read: give it every state that may hold the resource.

## Keep it current

Once adopted, `arkwarden-import drift` shows what changed in the cloud since you applied, and can write it into the code, so the next apply doesn't revert it. Schedule it with the [GitHub Action](https://github.com/arkwarden-io/arkwarden-import/blob/main/action/README.md), or [GitLab CI and Azure Pipelines](ci.md). See [Drift](drift.md).

## Hand off to ArkWarden Refactor (opt-in)

If you also run [ArkWarden Refactor](https://github.com/arkwarden-io/arkwarden-refactor), the Action can start its workflow when it opens the import pull request. Import and Refactor stay separate: the import is as deterministic as without it, and the hand-off only dispatches a workflow of your repository.

Set `refactor-workflow` to the file name of that workflow, and keep `pull-request: "true"`:

```yaml
permissions:
  contents: write
  pull-requests: write
  actions: write  # dispatch the Refactor workflow
steps:
  - uses: arkwarden-io/arkwarden-import/action@<sha>
    with:
      # ...
      pull-request: "true"
      refactor-workflow: arkwarden-refactor.yml
```

When the run creates or updates the pull request, the Action dispatches the workflow on the default branch with the import branch, the pull request's number and the stage (`arkwarden_import_branch`, `arkwarden_import_pr` and `arkwarden_stage`). With the only stage, `tidy`, Refactor opens a pull request stacked on the import branch that tidies the generated code, and proves that it is equivalent: the plan has no changes. Any fixes come later, as pull requests from Refactor's own runs after the import is merged.

- Nothing is dispatched when the run changed nothing, so it left no pull request to hand off. The `refactor-dispatched` output says whether it dispatched.
- The token is `pull-request-token`, which needs `actions: write` to dispatch a workflow. The default `github.token` has it when the job's `permissions` do. The workflow must exist on the default branch and have a `workflow_dispatch` trigger with those three inputs.
- A dispatch that fails, such as for a missing permission, is a warning: the import and its pull request are kept.
- `refactor-workflow` must be a plain file name ending in `.yml` or `.yaml`, in the same repository, and needs `pull-request: "true"` (not `discover: true`, whose pull request holds only the selection file); the Action refuses anything else before it installs anything. See the [Action's inputs](https://github.com/arkwarden-io/arkwarden-import/blob/main/action/README.md#inputs).

## Governed adoption without HCP Terraform

You can review, check and keep a record of what is adopted without running the state in HCP Terraform. Each step is a file in your repository or a check in your pipeline. `discover` writes the selection file, which lists every resource and says whether it is included and why, and the [GitHub Action](https://github.com/arkwarden-io/arkwarden-import/blob/main/action/README.md) imports only what the file in your repository includes, so a change to what is imported is a commit that can be reviewed. The import arrives as a pull request, and nothing changes on the default branch until someone reviews and merges it; your branch protection, required reviews and required checks decide who may. Every root in the pull request has passed the [verification gate](output.md#verification-gate), including a plan with no changes, the scanners and a check that no secret is written, and the report says what was imported, left out and failed. `drift` then checks the roots against the cloud on a schedule: it reports the changes, writes a decisions file with an entry for each that you review and commit, and writes the cloud's values into the code only for the changes accepted there, in a pull request again. With `sign-evidence`, the run's report and [export documents](export.md) are signed as the workflow, with [Sigstore](https://docs.sigstore.dev/), and committed with the configuration, so the repository alone shows which workflow, at which commit, produced them. The state stays in the backend you choose (S3, Azure Blob Storage or Google Cloud Storage; see [Configuration](configuration.md)). What this does not do: it doesn't run `terraform apply`, hold the state's lock, approve applies or enforce policy on them, which stay with your own pipeline.
