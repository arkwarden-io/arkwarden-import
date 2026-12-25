# Troubleshooting

Find the message you see, or the exit code, below. ArkWarden Import logs to stderr, and records what an import did in the `_reports/` directory of the output (`infrastructure/_reports/` by default): `report.md` for people and `report.json` for tools (see [Report](output.md#report)). `arkwarden-import report [output-directory]` prints it again.

## Exit codes

| Code | What happened | Where to look |
|---|---|---|
| 0 | Everything found was imported | Nothing to do |
| 1 | Something couldn't be imported; the log ends with `output is incomplete` and says what to pass. Most often it is `output is incomplete; rerun with --allow-partial to accept partial output`. When roots were left as they were, it says to pass what each one names | `report.json`, below |
| 2 | The import couldn't run: no credentials, no Terraform, a registry no root could reach, state that can't be read, or `--policy-fail-on` refused a selection file with an `include` rule, `defaults.include: true` or `--with-dependencies`, which import resources no entry names, so the gate could not judge them (give every resource an entry with `discover`, drop those, or run without `--policy-fail-on`; see [Policy before import](usage.md#policy-before-import)) | The last line of the log |
| 3 | Something couldn't be imported, `--allow-partial` is set (`output is incomplete (--allow-partial is set)`), and the output has the rest | `report.json`, below |
| 4 | `arkwarden-import drift --detailed-exitcode` found drift the code doesn't take yet | `_reports/drift.md` (see [Drift](drift.md)) |
| 5 | `arkwarden-import drift --detailed-exitcode`: a change it was told to accept failed verification, so its edit wasn't written | `_reports/drift.md`: the change's reason (see [Drift](drift.md#accepting-changes)) |
| 6 | `--policy-fail-on` stopped the import: a selected resource has a finding of your `--policy` rules at or above the level (or, with `--policy-fail-on-unjudged`, its tags weren't read), and nothing was read or generated | `_reports/report.md`, "Policy before import" (see [Policy before import](usage.md#stopping-an-import-on-findings)) |
| 130 | The import was interrupted with Ctrl-C (SIGINT) | `report.json` lists what was done before it stopped |
| 143 | The import was terminated (SIGTERM), as by a CI runner cancelling the job or a timeout | `report.json`, as for 130 |

See [Exit codes](output.md#exit-codes). A failed check of the [verification gate](output.md#verification-gate) counts as something that couldn't be imported.

### Reading report.json

What went wrong is in three places of `report.json`:

- `failures`: one line per thing that failed, such as a service that couldn't be listed (`service s3: ...`), a resource Terraform left out (`<directory>: <address> left out (see rejected.hcl): ...`) or a failed check (`<directory>: G3 plan failed: ...`).
- `directories[].left_out`: the resources of each root that Terraform left out, with its errors. The root's `rejected.hcl` holds their import blocks; [Provider errors](provider-errors.md) says what the errors in it mean.
- `directories[].checks`: the verification gate's checks of each root, with `passed` and the `details` of a failure; `directories[].error` says why nothing in a root was imported.

With [jq](https://jqlang.org/):

```sh
jq -r '.failures[]?' infrastructure/_reports/report.json
jq -r '.directories[] | .path as $dir | .left_out[]? | "\($dir): \(.address): \(.errors | join("; "))"' infrastructure/_reports/report.json
jq -r '.directories[] | .path as $dir | .checks[]? | select(.passed | not) | "\($dir): \(.name): \(.details // [] | join("; "))"' infrastructure/_reports/report.json
```

## Nothing runs (exit 2)

The run stops at once, usually before it lists anything, with one line. These are the lines you will meet first. They are the real messages; your account, region and IDs will differ.

| Message | Cause and fix |
|---|---|
| `--services is required (flag or config file)` | Name the services, such as `--services=vpc,subnet,sg,s3`, or `'*'` for all but the opt-in ones. |
| `--services: aws has no service ec2 (arkwarden-import services aws lists them); ec2: did you mean ec2_instance, ecr, ecs, acm, ebs?` | `ec2` is not a service name; the message names the nearest ones. EC2 instances are `ec2_instance`. Run `arkwarden-import services aws` for the names (`azure` and `google` have their own). |
| `say what to import: --selection with a file from arkwarden-import discover, or --all for everything the default rules select` | A provider command needs one of the two. Run `discover` first, or pass `--all`. |
| `use either --selection or --all` | Pass one, not both. |
| `aws: which account and region the resources are in: failed to refresh cached credentials, no EC2 IMDS role found, ...` | AWS found no credentials. Set `AWS_PROFILE` or `--profile`, or the `AWS_ACCESS_KEY_ID` variables, and check with `aws sts get-caller-identity`. |
| `... find the AWS account: operation error STS: GetCallerIdentity, ... api error InvalidClientTokenId: The security token included in the request is invalid.` | The credentials exist but AWS refuses them: a wrong or revoked key. An expired session token or SSO login gives a similar STS error: sign in again, then rerun `aws sts get-caller-identity`. |
| `... Post "https://sts.eu-west-99.amazonaws.com/": dial tcp: lookup sts.eu-west-99.amazonaws.com ...: no such host` | A DNS error that names `sts.<region>` means the region name is wrong. Check `--regions`. |
| `no Azure subscription to import: set ARM_SUBSCRIPTION_ID, or name subscriptions with --subscriptions or --management-group` | Azure needs a scope. `az login`, then `export ARM_SUBSCRIPTION_ID=<subscription ID>`. |
| `say which projects to import: --projects, --organization or --folders` | Google Cloud has no default project. Pass `--projects=<project ID>`. |
| `the picker needs a terminal: edit the selection file instead` | `pick` and `discover`'s picker need a terminal. Edit `selection.yaml`, or pass `--pick=false` to `discover`. |
| `--managed-state=backend needs an S3, GCS or azurerm backend in the configuration file` | Add a `backend` to the file `--config` names, or name the state with a path or URL. It fails before anything is listed, and `--check` catches it. |
| `mkdir infrastructure: permission denied` | The output directory is not writable. In a container started with a bind mount, see [The container user](install.md#the-container-user). |
| `install terraform: ...` or `install tofu: ...` | No engine, and the download failed. See [Terraform can't be found or downloaded](#terraform-cant-be-found-or-downloaded). |

`--check` runs the flag and file checks without listing anything. It does not test credentials.

## Some resources fail on the first run (exit 1)

An import into a real account can end with a few resources Terraform could not import or generate valid configuration for. Those go to the root's `rejected.hcl`, with Terraform's errors, and the log ends with `output is incomplete`. The rest of the root is fine. You can plan and apply it, and decide later what to do about the rest. [Provider errors](provider-errors.md) explains each message. `--allow-partial` accepts this and exits 3, which is useful in CI.

## A root already exists

```text
infrastructure/aws/123456789012/eu-west-2 is a root an earlier import generated, which may be in use: pass --regenerate to generate it again, or --incremental to add what is new to it
output is incomplete: roots were left as they were; pass what each one above names to generate it
```

This is exit 1. Importing again into a root an earlier import finished is refused, so the run can't overwrite a root that is in use. Pass `--incremental` to add what is new, or `--regenerate` to generate the root again (see [Usage](usage.md#choosing-what-to-import)).

## The state already has the resource

You may meet this after the import, when you run Terraform.

- **`imports.tf` is still there after you applied.** This is harmless. Terraform ignores an import block for an address that is already in state, so the next plan says `No changes`. This was checked with Terraform 1.16 on a test resource: even a different `id` in the block was ignored. Delete the file when you like.
- **You applied twice.** The second apply has nothing to do. The first one wrote the state.
- **`imports.tf` is still there, and a resource was deleted in the cloud.** The plan fails with `Cannot import non-existent remote object`. Delete that import block, and the resource's block too (see [Provider errors](provider-errors.md)).
- **The same resource is in two states.** Terraform can't tell: each state believes it owns the object. Import with `--managed-state` pointing at the other state, so ArkWarden Import leaves it out. If it is already in two, run `terraform state rm <address>` in one of them (that changes only the state, not the cloud).
- **A later `--incremental` import doesn't know what a root has.** Once `imports.tf` is deleted, pass `--managed-state` too, such as `--managed-state=infrastructure` for local state (see [Quickstart](quickstart.md#5-keep-it-up-to-date)).

## Throttling and rate limits

A cloud that throttles you answers with its own message, typically `Throttling` or `Rate exceeded` on AWS, a `429` or `TooManyRequests` on Azure, a `429` with `RESOURCE_EXHAUSTED` on Google Cloud. ArkWarden Import retries first:

- AWS calls back off and retry, up to 10 attempts in the SDK's adaptive mode (`AWS_RETRY_MODE` and `AWS_MAX_ATTEMPTS` change that).
- Google Cloud calls that return `429` or a temporary `5xx` are tried up to 10 times, waiting longer each time, up to 30 seconds.

When retries run out, the service fails and is reported (`service <name>: ...`), and the run does not pass as complete. To lower the load:

| Flag | Default | Lower it to ease |
|---|---|---|
| `--rate-limit` | 20 | requests a second per API, while listing |
| `--list-parallel` | 4 | services listed at once |
| `--parallel` | 1 | accounts, subscriptions, projects and regions imported at once |
| `--engine-parallelism` | 0 (Terraform's own 10) | resources Terraform plans at once, which is where the provider's read calls come from |

Then run the same command again with `--resume`, which keeps what finished. See [Performance](performance.md).

## Access denied

A service fails with the cloud's denial in its message, `service <name>: ...`, and the import exits 1 (or 3 with `--allow-partial`): `AccessDenied` or `UnauthorizedOperation` on AWS, `AuthorizationFailed` on Azure, a `403` with `PERMISSION_DENIED` on Google Cloud. A service denied only a part, such as one Route 53 hosted zone's records or an Azure child resource list, keeps the rest it listed. A resource Terraform couldn't read is left out instead, with Terraform's error, in `rejected.hcl` and `left_out` (see [Provider errors](provider-errors.md)).

- Run as the principal the [permissions templates](permissions.md) grant: on AWS `ReadOnlyAccess` with the data-read deny, on Azure Reader, on Google Cloud `roles/viewer`, `roles/iam.securityReviewer` and `roles/cloudasset.viewer`.
- On AWS, the templates deny `kms:Decrypt`, so SSM `SecureString` parameters fail to import by design (see [Permissions](permissions.md#aws)).
- On Google Cloud, `roles/viewer` can't read a Memorystore for Redis instance's AUTH string, so an instance with AUTH enabled fails to import by design, with `Error reading AuthString` (see [Permissions](permissions.md#google-cloud)).
- `--allow-partial` keeps everything else and exits 3; `--skip=<service>` leaves out a service you can't read.
- If the templates should grant what was denied, please [open an issue](https://github.com/arkwarden-io/arkwarden-import/issues) with the resource type and the message.

## A service took too long

`service <name>: listing took longer than --list-timeout 30m0s, so it stopped: what it listed by then is imported, but more may be missing` means the service didn't finish listing one account and region, subscription or project in time. What it listed is in the output, but the run doesn't pass as complete. Raise `--list-timeout` (`0` for no limit), name fewer `--services`, or on AWS skip services a region doesn't use with [`--resource-explorer`](aws.md#resource-explorer).

## A Terraform command took too long

`terraform plan: timed out after 1h0m0s` (or `terraform init: ...`, `terraform validate: ...`) means one Terraform or OpenTofu command of a root ran longer than `--engine-timeout`, one hour by default. The command is stopped and that root fails; with `--parallel`, the other accounts, subscriptions or projects carry on. A provider retrying an endpoint it can't reach, or a module download that stalls, are the usual causes: run with `TF_LOG=debug` to see which. For a very large root, raise `--engine-timeout` (`0` for no limit). Terraform plans and applies ten resources at once; `--engine-parallelism <n>` (or `engine-parallelism` in the configuration file) passes `-parallelism=<n>` to every plan and apply ArkWarden Import runs, which a very large root whose provider allows more calls finishes sooner with, and ArkWarden Import warns when a root has more than 2,000 resources, where splitting it with `--layout` helps too. Setting `TF_CLI_ARGS` does not do this: ArkWarden Import runs Terraform without it. `arkwarden-import verify` takes the flag too.

## AWS: Resource Explorer isn't set up

With `--resource-explorer`, a log line such as `aws: Resource Explorer can't rule out services in eu-west-2: no index; listing every service` isn't an error: ArkWarden Import lists every service in that region, as it does without the flag, which only takes longer. The reason after the region says what is missing:

| Reason | Fix |
|---|---|
| `no index` | Turn Resource Explorer on in the account, in its console |
| `the index is ...` | Wait until the index is active |
| `the index dates from ..., less than a day ago, ...` | Wait a day: a new index may not have found every resource yet |
| `no default view`, or `no default view, and in <region>, where the index replicates to: ...` | Create a default view in the region, or in the region of the aggregator index |
| `not allowed resource-explorer-2:<action> (...)` | Grant the action; `ReadOnlyAccess` has it |

The view must have no filter and cover its own account only. See [Resource Explorer](aws.md#resource-explorer).

## Google Cloud: the Cloud Asset API is disabled

The `cloud_asset` service fails with `searching project <project>: ...` and a `403` whose reason is `SERVICE_DISABLED`: the Cloud Asset API isn't enabled in the project your credentials' quota goes to, which isn't always the project imported. Enable it there:

```sh
gcloud services enable cloudasset.googleapis.com --project=<project>
```

With user credentials from `gcloud auth application-default login`, the quota project is the one `gcloud auth application-default set-quota-project <project>` sets; with a service account, its own project. A `403` that names `serviceusage.services.use` means user credentials whose quota project doesn't let you use it: grant `roles/serviceusage.serviceUsageConsumer` there, or set a quota project that does. A `403` that names `cloudasset.assets.searchAllResources` instead means the principal lacks `roles/cloudasset.viewer`. See [Cloud Asset Inventory](google.md#cloud-asset-inventory) and [Permissions](permissions.md#google-cloud).

A project without the Cloud DNS, Cloud SQL Admin or Cloud Scheduler API enabled has nothing for `dns`, `cloudsql` or `schedulerJobs` to list: that is logged, not a failure.

## Azure: roles

- **Reader** on the subscriptions, or on a management group above them, is what listing needs. Without it, Resource Manager answers `AuthorizationFailed`, and Resource Graph returns only what the identity can read, so an import can find less than there is rather than fail. See [Permissions](permissions.md#azure) and [Resource Graph](azure.md#resource-graph).
- **`--managed-state https://<account>.blob.core.windows.net/...`** reads blobs, which Reader can't: the import stops with `state <source>: ...` and Azure's `AuthorizationPermissionMismatch` (403). Give the identity **Storage Blob Data Reader** on the storage account or the container, or set `ARM_ACCESS_KEY` or `ARM_SAS_TOKEN` (see [Choosing what to import](usage.md#choosing-what-to-import)).
- A storage account's queue and table service settings need the account's keys or a storage data role too, so the default selection leaves them out (see [Permissions](permissions.md#azure)).

## Terraform can't be found or downloaded

The import exits 2 when it has no engine to run:

- `install terraform: ...`: no Terraform 1.5 or later was on `PATH` or in ArkWarden Import's cache, and downloading the newest tested release from `releases.hashicorp.com` failed, as it does offline or behind a firewall that blocks it. Install Terraform yourself, or pass its path with `--terraform-path`.
- `install tofu: ...`: no OpenTofu 1.6 or later was on `PATH` or in ArkWarden Import's cache, and downloading the newest tested release from `get.opentofu.org` and `github.com` failed, as it does offline or behind a firewall that blocks them, or `the checksums aren't signed by OpenTofu's key` or `doesn't match its checksum`, when what came back isn't what the OpenTofu project published: nothing is installed then. Install OpenTofu yourself, or pass its path with `--terraform-path`.
- A log line `terraform: not using <path>: ...` says why a binary on `PATH` was passed over, such as a version older than 1.5.

The [container image](install.md#container-image) has pinned Terraform and OpenTofu binaries. A downloaded Terraform or OpenTofu is kept in ArkWarden Import's cache directory (below) for the next run, and replaced if it is newer than the release ArkWarden Import is tested with.

An import also needs the registry: `look up registry.terraform.io/hashicorp/aws versions: ...` means ArkWarden Import couldn't ask it for the provider's releases, which it pins the newest of, and Terraform downloads the provider from it too, so there is no fully offline import. Behind a proxy, set `HTTPS_PROXY` (and `NO_PROXY`), which ArkWarden Import and Terraform both read; a proxy that re-signs TLS needs its certificate authority trusted (see [Behind a TLS-intercepting proxy](configuration.md#behind-a-tls-intercepting-proxy)). Where the registry's modules can't be reached, `--modules=local` uses generated local modules only (see [Modules](modules.md)).

## Disk space for providers

`terraform init` failing with `no space left on device` means the providers didn't fit: the AWS provider alone is about 700 MB unpacked. ArkWarden Import gives every Terraform it runs one plugin cache, so each provider version is downloaded once, and Terraform links the roots' providers to it where it can. The cache is `arkwarden-import/plugins` under the user cache directory: `$XDG_CACHE_HOME`, or `~/.cache`, on Linux, `~/Library/Caches` on macOS and `%LocalAppData%` on Windows. It replaces any `TF_PLUGIN_CACHE_DIR` you set. Runs on one machine share it: each `terraform init` holds the lock of `arkwarden-import/plugins.lock` next to it, so another run waits, logging that it does, rather than install the same provider at the same time. The system releases the lock of a run that is killed.

- Leave a few GB free there, and more for both engines: Terraform's and OpenTofu's registries give the same provider separate copies.
- Each new provider release adds a version; deleting `arkwarden-import/plugins` frees them all, and the next import downloads what it needs again.
- On Linux, `XDG_CACHE_HOME` moves the cache to a larger disk.

The lock file a root gets, `.terraform.lock.hcl`, holds the provider's checksums for every platform, so the root initialises on Linux, macOS and Windows alike. If you set `TF_PLUGIN_CACHE_MAY_BREAK_DEPENDENCY_LOCK_FILE`, or a provider mirror in your CLI configuration, Terraform and OpenTofu record the current platform's checksum only, and say so; run `terraform providers lock -platform=linux_amd64 -platform=darwin_arm64 -platform=windows_amd64` (with the platforms your team uses) in the root before you commit it.

## Emulators

ArkWarden Import can list a local emulator instead of a cloud, as its end-to-end tests do:

- **AWS:** `AWS_ENDPOINT_URL=http://localhost:4566` sends the AWS SDK's calls, and the Terraform provider's, to an emulator such as [Floci](https://github.com/floci-io/floci).
- **Google Cloud:** `ARKWARDEN_IMPORT_GOOGLE_ENDPOINT=http://localhost:4588` sends the listers' calls to an emulator, without credentials. Point the Terraform provider there too, with its `GOOGLE_*_CUSTOM_ENDPOINT` variables.
- **Azure:** `ARM_ENVIRONMENT=stack` with `ARM_METADATA_HOSTNAME` names an emulator as a custom cloud, which the host must trust the TLS certificate of. An emulator without Resource Graph needs the [services that list through Resource Manager](azure.md#services-to-name) instead of `--services='*'`.

An emulator doesn't enforce permissions or return every attribute a cloud does, so an import that works there can still fail on a real account. The [end-to-end tests' README](https://github.com/arkwarden-io/arkwarden-import/blob/main/e2e/README.md) shows each setup and what each emulator lacks.
