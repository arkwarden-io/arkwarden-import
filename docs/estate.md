# Estate: what nothing manages

`arkwarden-import estate` turns what [`discover`](usage.md#choosing-what-to-import) listed into a ranked view of the resources no Terraform state manages. For each account and region, subscription or project it says how much of what was listed Terraform covers and whether the listing was whole, and then it ranks the unmanaged resources, so that the first ones to bring under Terraform are at the top.

```sh
arkwarden-import discover aws --managed-state=backend --config import.yaml
arkwarden-import estate
arkwarden-import estate infrastructure --scope 'aws/123456789012/*' --top 50
arkwarden-import estate --format json > estate.json
```

To see the same view as soon as `discover` has written its selection file, give `discover` the flag `--report` (see [In discover, and in the Action](#in-discover-and-in-the-action)).

It reads files and nothing else: no cloud call, no network call, and no attribute of any resource. It reads the selection file `discover` wrote (`--selection`; by default `selection.yaml` in the output directory, or in the current directory if you named no output directory) and the inventories `discover` saved in the output directory (default `infrastructure`), and only to learn how each listing was made. It says which selection file it read, on stderr. Run `discover` again, and `estate` again, to see what changed.

## What it says of each scope

A scope is where `discover` listed, such as `aws/123456789012/eu-west-2`, or `aws/123456789012/global` for services AWS keeps in no region. For each one:

| Column | Means |
|---|---|
| Listed | Resources in the selection file |
| Managed | A Terraform or OpenTofu state, a root of the output, or the resource's tags say Terraform manages it |
| Other IaC | CloudFormation or another tool, such as Pulumi, manages it |
| Unmanaged | Nothing says anything manages it. These are what the ranking has |
| Cloud-managed | The cloud creates and manages it itself, such as a default VPC or a service-linked role |
| Left out | Someone excluded it in the selection file |
| Coverage | Managed, as a share of Managed, Other IaC and Unmanaged |
| Listing | `complete`, `partial` or `unknown`: see below |
| Unlisted types | How many of the catalogue's types the listing of this scope did not cover in full |

Cloud-managed and left-out resources are not counted in the coverage: they are not unmanaged through neglect. An entry you included again by hand that still carries a reason naming an owner (a state, a tag, another tool) counts as managed by that owner, as `export` counts it. For the state to count, pass `--managed-state` to `discover`: without it a resource Terraform manages is unmanaged here, unless its tags say otherwise.

### Whether the listing was whole

Coverage is a share of what was listed, so it is only as good as the listing:

- `complete`: the saved inventories show no `--id`, `--tag` or `--where` filter, no narrowing by the provider's own settings (Azure's `--resource-group`, AWS's `--resource-explorer`), no failure, and every service the provider lists by default.
- `partial`: they show a filter or such a narrowing, a failure that names a service, or a default service that did not run, such as a `--services` list that leaves one out. What it didn't list is missing from every count.
- `unknown`: no saved inventory says how the scope was listed (the output directory has none, or its provider is not in this build). Read the numbers as of what was listed.

"Unlisted types" is a count of the catalogue's types, including types no lister covers yet. A `complete` scope can have some: it means the listing did everything the provider can do, not that every kind of resource was found. An inventory saved by an earlier release does not record that narrowing, so one made with `--resource-group` or `--resource-explorer` reads as not narrowed: run `discover` again.

### Other teams and unclear owners

With an [`ownership` section](configuration.md#ownership-import-only-what-is-yours), two more counts appear when they aren't zero. `other_team` counts what other teams own, apart from what you left out, and outside the coverage. `owner_unclear` counts what nobody has claimed. Those stay in `unmanaged` and in the ranking, with `team_hint` where there is one, as someone still has to decide. `--out-selection` doesn't take an unclear resource your selection file leaves out.

## The ranking

The ranking is of the unmanaged resources only. A resource's place comes from what its type is, from a table built into the tool (`internal/estate/tiers.txt`): every type in the built-in catalogue has a line, and a test fails if one is missing.

| Tier | Points | Kinds | Examples |
|---|---|---|---|
| critical | 4 | `iam`, `keys`, `network_edge`, `secrets` | roles, users, policies, role assignments, service accounts, bucket and queue policies; KMS and Key Vault keys, certificates; security groups, network security groups, firewall rules, internet gateways, load balancers, API gateways, WAF; secret stores |
| high | 3 | `data` | buckets, storage accounts, databases, disks, snapshots, registries |
| medium | 2 | `compute`, `messaging`, `network`, `audit` | instances, clusters, functions, queues, topics, VPCs, subnets, routes; audit trails and security services (CloudTrail, GuardDuty) |
| low | 1 | `observability`, `dns`, `other` | log groups, alarms, dashboards, DNS records, anything else |

The score is the tier's points. The order is score, then kind (in this order: `iam`, `keys`, `network_edge`, `secrets`, `data`, `compute`, `messaging`, `network`, `audit`, `observability`, `dns`, `other`), then each scope in turn within a kind, then type, ID and scope. Taking each scope in turn means the first resource of every scope, by type and ID, comes before the second of any, so that `--top` does not fill with one account or cloud. Two runs over the same listing give the same list, whatever order `discover` found the resources in. Each entry says why in a code, such as `tier:iam`, never in text taken from the cloud. The OCSF inventory of [`export`](export.md#the-ocsf-inventory) carries the same tier and kind on every resource, as the labels `severity:<tier>` and `severity_why:<kind>`, so another tool ranks the way this one does.

What this ranking is not: it doesn't read a resource's settings (whether a bucket is public, or a key rotated), it doesn't know who made the resource or when it last changed, and a type the table doesn't have, such as one a `--catalogue` file adds, ranks low as `other`. It is an order to work through, not a risk assessment.

## From the ranking to an import

`--out-selection <file>` writes a selection file that imports the highest resources of the ranking and nothing else, for review. It is a short file in the format `discover` writes, so you review it as you would that one, then import it:

```sh
arkwarden-import estate --select-top 50 --out-selection first-batch.yaml
arkwarden-import aws --selection first-batch.yaml --config import.yaml
```

It has `version: 1`, `defaults: {include: false}`, and an entry for each resource picked, with its `type`, `id` and `scope`, `include: true` and the note `from estate ranking`. Nothing of the resource's name, tags or settings is in it; the `naming` convention of the file it ranked is kept, so the import judges names the same way. The defaults leave out everything the file does not name, so the import takes exactly those resources and nothing created since. The same ranking always writes the same file.

- `--select-top <n>` is how many of the ranking it takes: 50 unless given, at most 500, so that each batch is small enough to review in one pull request. `--top` only limits what is printed.
- The picks are the first of the ranking in the order above, each scope in turn, so a batch spans your accounts and clouds rather than filling with one. `--scope` limits the picks to the scopes it matches, as it limits the ranking; a pattern that matches no scope is an error, and nothing is written.
- It never overwrites a file, since a selection file may hold decisions people made, discover's own included: give a new name, or remove the file. Where no unmanaged resource is left to pick it fails and writes nothing.
- It reads files and makes no cloud call, like the rest of `estate`. Pass `--managed-state` to `discover` first, so that what has moved into a state since is not picked again.

Run `discover` and `estate` again after the import is merged, and the next batch is what is left.

## Options

| Flag | Does |
|---|---|
| `--selection <file>` | The selection file to read |
| `--scope <pattern>` | Only scopes that match, `*` standing for any text; repeat or comma-separate for several. The totals follow. A pattern that matches no scope is an error (exit 2) that lists the scopes there are |
| `--top <n>` | Keep the first `n` of the ranking (default 20); 0 keeps all. The counts always cover every resource |
| `--out-selection <file>` | Also write a selection file of the highest of the ranking (see above); the file must not exist |
| `--select-top <n>` | With `--out-selection`, how many of the ranking it takes (default 50, at most 500) |
| `--format markdown\|json` | Markdown for people, a job summary or a pull request (the default), or JSON |

## JSON

`--format json` prints one document with `schema_version` 1. It has `totals`, `unmanaged_by_tier`, `scopes` (each with the counts, `unmanaged_by_tier` and `listing`), `unmanaged_by_type` and `ranking`. A coverage with nothing to count is `null`, and `listing.unlisted_types` is left out where the listing is `unknown`. Its JSON Schema (closed, 2020-12) is [`schemas/estate-v1.schema.json`](https://github.com/arkwarden-io/arkwarden-import/blob/main/schemas/estate-v1.schema.json), which a release also publishes; keys are added and never removed or changed within the version (see [Stability](reference/stability.md#json-documents)).

Resource IDs and names are printed as they are in the selection file, which is where `discover` put them. Tags are never printed.

## In `discover`, and in the Action

`discover --report` prints this view after it has written the selection file, with the defaults of `estate`: every scope and the top 20. It reads the files `discover` has just written, so it adds no request to the cloud. With the default text format it prints the Markdown (the picker, if one opens, follows it); with `--format json` the summary has the same document under an `estate` key, and its other keys are as they were. Without `--report` the output is unchanged.

The [Action](https://github.com/arkwarden-io/arkwarden-import/tree/main/action#discover-and-verify) can put the view in its job summary: with `discover: "true"`, set `estate-summary: "true"` (off by default), and a step after the discover runs `arkwarden-import estate` on what it wrote and adds the Markdown to the job summary. If the ranking can't be made, the step warns and the run goes on.
