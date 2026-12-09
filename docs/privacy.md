# Privacy

ArkWarden Import collects no telemetry. It has no analytics, crash reports or update checks, and it sends nothing about you, your machine or your estate to its authors or anyone else.

## What it connects to

A run connects only to what it needs, with the credentials you give it:

- **Your clouds' APIs**, to list and read the resources it imports: AWS, Azure Resource Manager and Resource Graph, and Google Cloud's APIs and Cloud Asset Inventory. The [permission templates](permissions.md) grant read access alone.
- **The Terraform or OpenTofu it runs.** `terraform init` downloads providers and modules from their registries (registry.terraform.io, registry.opentofu.org) and from the module sources a root names, as it does for any configuration. ArkWarden Import sets `CHECKPOINT_DISABLE=1` for the Terraform it runs, unless you set it yourself, so Terraform doesn't send HashiCorp its version and platform at each start.
- **The Terraform Registry's API** (registry.terraform.io), to list the releases of each provider a root pins and, to apply the minimum release age and the [hold on HashiCorp releases](versions.md), when each was published. It sends the provider's name only.
- **HashiCorp's release site** (releases.hashicorp.com), only when a run uses Terraform and finds none new enough on `PATH` or in its cache, to download the newest release of the minor version ArkWarden Import is tested with (Terraform 1.17) that is no newer than the [hold on HashiCorp releases](versions.md) allows, checked against HashiCorp's signed checksums.
- **OpenTofu's release site** (get.opentofu.org, for the list of releases, and github.com, for the files), only when a run uses `--engine=tofu` and finds no OpenTofu new enough on `PATH` or in its cache, to download the newest release of the minor version ArkWarden Import is tested with (OpenTofu 1.13). ArkWarden Import checks the list of checksums against the OpenTofu project's signing key, which it holds, and the archive against the list.
- **The state you point it at**, with `--managed-state` or `arkwarden-import drift`: an S3, Blob Storage or Cloud Storage backend, or HCP Terraform with the token `terraform login` saved (see [Choosing what to import](usage.md#choosing-what-to-import)).

## What it writes

- **The output directory** (`arkwarden-import-out` by default): the generated configuration, the report and, under `.arkwarden-import/`, the inventory of what was listed. The inventory describes the estate as state does, so keep the directory where you would keep state. Secrets never go into the configuration, the report or the logs (see [Output](output.md)).
- **A cache** in your user cache directory (`arkwarden-import` under it), for the Terraform it downloads and the providers Terraform installs.

## Export

`arkwarden-import export` is opt-in: nothing runs it for you. It is local: it reads the output directory of an import, makes no network calls and uploads nothing, so whether the file goes anywhere is for you to decide. (The GitHub Action can send the documents for you, but only when you set `control-plane-url`: see below.) It writes one document, to standard output or to `--out-file`:

- **`inventory`**: for each resource its type, ID, account, region, name, tags and who manages it, with counts by type and scope. Tags whose key or value looks like a secret are dropped, and you can drop more with `--drop-tag` and `--drop-tags`, or hash IDs and names with `--hash-ids` under a key only you hold.
- **`run`**: the command, the outcome and, for an import, the exit code, the versions of ArkWarden Import and Terraform or OpenTofu, and the counts.
- **`gate`**: whether each check of the verification gate passed, with reason codes from a fixed list.
- **`graph`**: a node for each imported resource and module call, with its type, ID, account and region (a module call has its registry source and version), the environment of its root if it has one, and its address in the configuration and the path of its root, and an edge for each reference between them; never a name, an attribute or a value. `--hash-ids` hashes the IDs, the addresses and the roots, and `--drop-addresses` leaves the addresses and the roots out.
- **`drift-summary`**: for each root and environment, how many changes in the cloud drift found, by outcome and resource type, and the addresses of the resources that changed, never what they changed to. `--hash-ids` hashes the addresses, and `--drop-addresses` leaves them out.
- **`ocsf-findings`**: the checks of the verification gate that failed or were skipped, for each root, as OCSF events with the check's name and its reason codes, the path of the root and, for a root an import generated, where its state is and the repository and commit if you name them or GitHub Actions sets them; never what a check says about an address or a value. `--hash-ids` hashes the path and the state URL, and `--drop-addresses` leaves them out.
- **`ocsf-inventory`**: the inventory's resources as OCSF events, one for each, and, for a resource the import took over, its address in the configuration, the module call it is in and the path of its root, the URL of its root's state if you pass the configuration file with `--config`, and the repository and commit if you name them or GitHub Actions sets them. Each resource also says what the import did with it. `--hash-ids` hashes the addresses, paths and state URLs, and `--drop-addresses` leaves them out.

It holds no attributes, values or messages, and, but for the addresses of the drift summary, the graph and the OCSF inventory and the paths of the roots in the graph, the OCSF inventory and the OCSF findings, no resource addresses or paths. Each document is checked against its schema before it is written. See [Export](export.md).

## The GitHub Action and the MCP server

The [GitHub Action](https://github.com/arkwarden-io/arkwarden-import/blob/main/action/README.md) runs ArkWarden Import in your own workflow, with your workflow's credentials, and downloads the release it runs from GitHub (with `diagram: "true"`, the ArkWarden Diagram CLI that draws the [diagram](https://github.com/arkwarden-io/arkwarden-import/blob/main/action/README.md#diagram-of-the-imported-estate) too, from GitHub's releases, and Node.js). It sends nothing anywhere else by default. Only if you set `control-plane-url` does it send anything: then it runs `arkwarden-import export` and sends only the [export](export.md) documents of the run (for an import the OCSF inventory, run, gate and graph, for a drift check the drift summary, and for a discover or a verify run the documents of that run; not the OCSF findings), with the redaction you chose, to that URL (HTTPS only), authenticated with the job's GitHub Actions OIDC token, to the endpoints under `/api/v1/ingest/`, and nothing else (with `sign-evidence`, the signed evidence too, which is not redacted, so the action refuses `control-plane-hash-ids` and `control-plane-drop-addresses` with it). See [Sending a run to a control plane](https://github.com/arkwarden-io/arkwarden-import/blob/main/action/README.md#sending-a-run-to-a-control-plane). The [MCP server](mcp.md) runs on your machine and talks to the AI host that started it over standard input and output. What the host does with the results, such as sending them to a model, is up to the host.
