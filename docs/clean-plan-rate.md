# Clean-plan rate

The clean-plan rate is the share of the resources ArkWarden Import imported whose generated Terraform plans with no changes. It is the claim the tool rests on, said as a number you can check, for each cloud and provider version.

The figures below come from the sandbox runs of 5 to 31 December 2026, listed one by one under [Recorded runs](#recorded-runs), the failed ones included. They are measurements of those commits, not of every later one.

| Cloud | Provider | Records | Clean / imported | Left out |
|---|---|---|---|---|
| AWS | hashicorp/aws 6.73.0 | 21 | 2813 / 2815 (99.9%) | 8 |
| Azure | hashicorp/azurerm 5.15.0 | 19 | 1481 / 1482 (99.9%) | 1 |
| Google Cloud | hashicorp/google 8.12.0 | 14 | 1785 / 1786 (99.9%) | 0 |

A resource imported by several runs counts once in each.

## What is counted

A resource is **imported** when the import wrote it into a root, as an `import` block and its configuration (`imported` on a directory of [`report.json`](output.md#report)). It is **clean** when the root it is in passes the verification gate's plan check, G3 (see [Verification gate](output.md#verification-gate)): a plan that imports every resource of the root and changes nothing else.

The rate is the clean resources divided by the imported ones, added up over the runs of a cloud and provider version.

- The plan is the one a team would run: the generated root, planned against the real account with the credentials the import used.
- A root is judged as a whole. If its plan shows a change to one resource, none of the root's resources counts as clean, as the report doesn't say which resource changed. The rate can therefore only be lower than the per-resource truth, never higher.
- For environments [merged into one root](configuration.md#merging-environments), the merged root's G3 check of an environment judges the resources of that environment's root. An environment whose stack was kept apart is judged by its own root, as any other. A merged root with no such check counts as not clean.
- A skipped G3 check of an environment the import didn't have, which the merged root records as not planned, is ignored: it says nothing about the environments the import did plan, so their resources are judged by their own check. The resources of the environment that wasn't planned, if the import wrote any, count as not clean, as does a merged root none of whose environments was planned.
- A root whose plan check didn't run, or was skipped, counts as not clean: no plan was read.

## What is excluded, and why

| Left out of the count | Why |
|---|---|
| Resources the import left out (`left_out`), or lost to a failed directory or service (`failed`) | They aren't imported. Both numbers are recorded next to the rate (`resources_left_out`), so a high rate can't hide a long list of what was dropped |
| Resources the selection excluded: managed by Terraform already, by another tool such as CloudFormation, or by the cloud itself | They were never candidates for the import (see [Audit](audit.md)) |
| Changes to sensitive arguments | The plan check gives the secret variables of values the provider marks sensitive placeholder values, so the arguments they set may change, and so may arguments a provider keeps only in state, such as a Google Cloud resource's `labels`. G3 passes over those, and so does the rate |
| Anything after the apply | The rate counts the plan of the import itself. The sandbox round trip goes further, applying the imports and planning again, and fails the run if anything would change, but it isn't part of the figure |

The estates the sandbox imports are small, made-up ones that hold the resource types the project tests. The rate says how well the tool does on them, not on your account. Run it on yours (below) to get the figure that matters to you.

## Where the numbers come from

The sandbox workflows (`sandbox-aws`, `sandbox-azure` and `sandbox-google`) each create an estate in a real account, import it with the read-only role, and destroy it. They run by hand, and only with the default options (import once, and `jsonencode` for AWS policies).

After the round trip, each run reads the `_reports/report.json` of its import with [`.github/scripts/clean-plan-rate.sh`](https://github.com/arkwarden-io/arkwarden-import/blob/main/.github/scripts/clean-plan-rate.sh) and uploads one small file, `clean-plan-rate.json`, as the artifact `sandbox-<cloud>-<estate>-<engine>-clean-plan-rate`, kept for 90 days. It holds counts and versions only, nothing of the estate:

```json
{
  "schema_version": 1,
  "cloud": "aws",
  "estate": "main",
  "provider": { "source": "hashicorp/aws", "version": "x.y.z" },
  "engine": { "name": "terraform", "version": "x.y.z" },
  "resources_imported": 0,
  "resources_clean": 0,
  "resources_left_out": 0,
  "date": "YYYY-MM-DD",
  "commit": "…"
}
```

(The numbers above are placeholders for the shape, not results.) The provider version is the one the root's lock file records, and the engine is Terraform or OpenTofu, with its version, as the import ran it.

To publish a rate, download the artifacts of the runs to include and add them up:

```sh
gh run download <run-id> --name sandbox-aws-main-terraform-clean-plan-rate --dir runs/aws-main-terraform
.github/scripts/clean-plan-rate.sh rate runs/*/clean-plan-rate.json
```

`rate` prints, for each cloud and provider version, the resources imported and clean, the rate as a percentage with one decimal, the engines and number of runs behind it, and the date and commit of the newest run.

## Recorded runs

Each row is the `clean-plan-rate.json` record a run uploaded, as it was uploaded. "Failed" means the run as a whole failed, at the stage named below the table. It still counts here if it had written a record.

| Date | Commit | Cloud (estate) | Engine | Provider | Clean / imported | Left out | Run |
|---|---|---|---|---|---|---|---|
| 2026-12-31 | `68fea463` | AWS (main) | Terraform 1.17.2 | 6.73.0 | 172 / 172 | 1 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/53006818050) |
| 2026-12-31 | `68fea463` | AWS (main) | OpenTofu 1.13.13 | 6.73.0 | 172 / 172 | 1 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/53006860765) |
| 2026-12-31 | `68fea463` | Azure (main) | Terraform 1.17.2 | 5.15.0 | 87 / 87 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/53006821998) |
| 2026-12-31 | `68fea463` | Azure (main) | OpenTofu 1.13.13 | 5.15.0 | 87 / 87 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/53006864483) |
| 2026-12-31 | `68fea463` | Google Cloud (main) | Terraform 1.17.2 | 8.12.0 | 157 / 157 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/53006827227) |
| 2026-12-31 | `68fea463` | Google Cloud (main) | OpenTofu 1.13.13 | 8.12.0 | 160 / 160 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/53006867973) |
| 2026-12-31 | `0cccb27c` | AWS (main) | Terraform 1.17.2 | 6.73.0 | 172 / 172 | 1 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/52920059300) |
| 2026-12-31 | `0cccb27c` | AWS (cfn) | Terraform 1.17.2 | 6.73.0 | 32 / 32 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/52920099959) |
| 2026-12-31 | `60d51fb1` | AWS (main) | Terraform 1.17.2 | 6.73.0 | 0 / 2 | 1 | [failed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/52865556808) |
| 2026-12-27 | `c53132b2` | AWS (main) | Terraform 1.17.2 | 6.73.0 | 164 / 164 | 1 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/52153997079) |
| 2026-12-27 | `c53132b2` | AWS (main) | OpenTofu 1.13.13 | 6.73.0 | 164 / 164 | 1 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/52154024283) |
| 2026-12-27 | `c53132b2` | Azure (main) | Terraform 1.17.2 | 5.15.0 | 88 / 88 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/52154006268) |
| 2026-12-27 | `c53132b2` | Azure (main) | OpenTofu 1.13.13 | 5.15.0 | 88 / 88 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/52154033048) |
| 2026-12-27 | `c53132b2` | Google Cloud (main) | Terraform 1.17.2 | 8.12.0 | 154 / 154 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/52154015446) |
| 2026-12-27 | `c53132b2` | Google Cloud (main) | OpenTofu 1.13.13 | 8.12.0 | 155 / 155 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/52154042610) |
| 2026-12-25 | `720af0c4` | Google Cloud (main) | OpenTofu 1.13.12 | 8.12.0 | 143 / 143 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/51743515715) |
| 2026-12-24 | `20438586` | AWS (main) | OpenTofu 1.13.12 | 6.73.0 | 164 / 164 | 1 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/51678713001) |
| 2026-12-24 | `66f60bb2` | AWS (main) | OpenTofu 1.13.12 | 6.73.0 | 164 / 164 | 1 | [failed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/51667456474) |
| 2026-12-24 | `66f60bb2` | Azure (main) | OpenTofu 1.13.12 | 5.15.0 | 87 / 87 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/51667460108) |
| 2026-12-15 | `74e85c75` | AWS (main) | Terraform 1.17.2 | 6.73.0 | 159 / 159 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/49602424941) |
| 2026-12-15 | `74e85c75` | Azure (main) | Terraform 1.17.2 | 5.15.0 | 87 / 87 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/49602430559) |
| 2026-12-15 | `74e85c75` | Google Cloud (main) | Terraform 1.17.2 | 8.12.0 | 138 / 138 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/49602436552) |
| 2026-12-12 | `f4198f02` | AWS (main) | Terraform 1.17.2 | 6.73.0 | 159 / 159 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48961465866) |
| 2026-12-12 | `f4198f02` | Azure (main) | Terraform 1.17.2 | 5.15.0 | 87 / 87 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48961468976) |
| 2026-12-12 | `f4198f02` | Google Cloud (main) | Terraform 1.17.2 | 8.12.0 | 136 / 136 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48961472089) |
| 2026-12-11 | `26ea74ec` | Azure (main) | Terraform 1.17.2 | 5.15.0 | 87 / 87 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48680542278) |
| 2026-12-10 | `65548530` | AWS (main) | Terraform 1.17.2 | 6.73.0 | 158 / 158 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48630899757) |
| 2026-12-10 | `65548530` | Azure (main) | Terraform 1.17.2 | 5.15.0 | 87 / 87 | 1 | [failed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48630908051) |
| 2026-12-10 | `65548530` | Google Cloud (main) | Terraform 1.17.2 | 8.12.0 | 134 / 134 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48630916389) |
| 2026-12-09 | `36828827` | AWS (main) | Terraform 1.17.2 | 6.73.0 | 158 / 158 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48374216748) |
| 2026-12-09 | `67d21e54` | AWS (main) | Terraform 1.17.2 | 6.73.0 | 158 / 158 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48258137391) |
| 2026-12-09 | `ab36e557` | AWS (main) | Terraform 1.17.2 | 6.73.0 | 158 / 158 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48249993740) |
| 2026-12-09 | `36828827` | Azure (main) | Terraform 1.17.2 | 5.15.0 | 87 / 87 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48374222554) |
| 2026-12-09 | `67d21e54` | Azure (main) | Terraform 1.17.2 | 5.15.0 | 87 / 87 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48258142350) |
| 2026-12-09 | `ab36e557` | Azure (main) | Terraform 1.17.2 | 5.15.0 | 87 / 87 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48249998002) |
| 2026-12-09 | `36828827` | Google Cloud (main) | Terraform 1.17.2 | 8.12.0 | 132 / 132 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48374228326) |
| 2026-12-07 | `7e0215ea` | Azure (environments) | OpenTofu 1.13.11 | 5.15.0 | 0 / 1 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47778073920) |
| 2026-12-06 | `98594bd4` | AWS (environments) | OpenTofu 1.13.11 | 6.73.0 | 14 / 14 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47705535862) |
| 2026-12-06 | `98594bd4` | AWS (main) | OpenTofu 1.13.11 | 6.73.0 | 154 / 154 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47700865568) |
| 2026-12-06 | `813f61f8` | AWS (main) | Terraform 1.17.2 | 6.73.0 | 121 / 121 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47641181443) |
| 2026-12-06 | `98594bd4` | Azure (environments) | OpenTofu 1.13.11 | 5.15.0 | 1 / 1 | 0 | [failed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47705538672) |
| 2026-12-06 | `98594bd4` | Azure (main) | OpenTofu 1.13.11 | 5.15.0 | 87 / 87 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47700868783) |
| 2026-12-06 | `813f61f8` | Azure (main) | Terraform 1.17.2 | 5.15.0 | 87 / 87 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47641183881) |
| 2026-12-06 | `98594bd4` | Google Cloud (environments) | OpenTofu 1.13.11 | 8.12.0 | 0 / 1 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47705541381) |
| 2026-12-06 | `98594bd4` | Google Cloud (main) | OpenTofu 1.13.11 | 8.12.0 | 122 / 122 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47700871622) |
| 2026-12-06 | `813f61f8` | Google Cloud (main) | Terraform 1.17.2 | 8.12.0 | 120 / 120 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47641185949) |
| 2026-12-05 | `93c60de2` | AWS (main) | Terraform 1.17.2 | 6.73.0 | 121 / 121 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47544409063) |
| 2026-12-05 | `93c60de2` | AWS (main) | OpenTofu 1.13.11 | 6.73.0 | 121 / 121 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47540943204) |
| 2026-12-05 | `9e7e2805` | AWS (main) | OpenTofu 1.13.11 | 6.73.0 | 128 / 128 | 0 | [failed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47529525866) |
| 2026-12-05 | `93c60de2` | Azure (main) | OpenTofu 1.13.11 | 5.15.0 | 87 / 87 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47543872990) |
| 2026-12-05 | `93c60de2` | Azure (main) | Terraform 1.17.2 | 5.15.0 | 87 / 87 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47540166142) |
| 2026-12-05 | `93c60de2` | Azure (main) | OpenTofu 1.13.11 | 5.15.0 | 86 / 86 | 0 | [failed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47537802311) |
| 2026-12-05 | `93c60de2` | Google Cloud (main) | Terraform 1.17.2 | 8.12.0 | 118 / 118 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47546591874) |
| 2026-12-05 | `93c60de2` | Google Cloud (main) | OpenTofu 1.13.11 | 8.12.0 | 116 / 116 | 0 | [passed](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47543621747) |

Why the runs marked failed did so:

- [52865556808](https://github.com/arkwarden-io/arkwarden-import/actions/runs/52865556808) (AWS, Terraform, 31 December): the later `--incremental` import also took in an Elastic IP address that an AWS service had allocated for itself, and its plan changed the tags of that address. The record counts that import's two resources, as its report had replaced the first one. Such addresses are now left out by default.
- [51667456474](https://github.com/arkwarden-io/arkwarden-import/actions/runs/51667456474) (AWS, OpenTofu, 24 December): a parameter in the account, not one of the sandbox's own, was left out because its import found no such resource. The test fails on anything left out.
- [48630908051](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48630908051) (Azure, 10 December): a custom role definition in the account was left out, as the provider rejected its ID.
- [47705538672](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47705538672) (Azure, 6 December): the merge of the environments could not read something it needed (`AuthorizationFailed`).
- [47537802311](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47537802311) (Azure, 5 December): the import missed the estate's Key Vault access policy.
- [47529525866](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47529525866) (AWS, 5 December): a later drift step failed to plan, with `Cannot import non-existent remote object`.

Runs that failed before writing a record, so they have no figure:

| Date | Commit | Cloud | Engine | Reason | Run |
|---|---|---|---|---|---|
| 2026-12-24 | `20438586` | Google Cloud | OpenTofu | Cloud Asset Inventory had not listed the estate's Cloud Run job after 30 minutes | [51678718911](https://github.com/arkwarden-io/arkwarden-import/actions/runs/51678718911) |
| 2026-12-24 | `66f60bb2` | Google Cloud | OpenTofu | Cloud Asset Inventory had not listed the estate's Cloud Run job after 30 minutes | [51667463754](https://github.com/arkwarden-io/arkwarden-import/actions/runs/51667463754) |
| 2026-12-09 | `67d21e54` | Google Cloud | Terraform | Cloud Asset Inventory had not listed a service account of the estate after 10 minutes | [48258074879](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48258074879) |
| 2026-12-09 | `ab36e557` | Google Cloud | Terraform | Cloud Asset Inventory had not listed the Cloud Run job and service account after 10 minutes | [48250002008](https://github.com/arkwarden-io/arkwarden-import/actions/runs/48250002008) |
| 2026-12-05 | `93c60de2` | Google Cloud | Terraform | The workflow could not sign in to Google Cloud | [47538115708](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47538115708) |
| 2026-12-05 | `93c60de2` | Google Cloud | OpenTofu | The workflow could not sign in to Google Cloud | [47537892291](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47537892291) |
| 2026-12-05 | `9e7e2805` | Google Cloud | OpenTofu | The workflow could not sign in to Google Cloud | [47529528472](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47529528472) |

Cancelled runs are not listed.

Two records, [47705541381](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47705541381) (Google Cloud) and [47778073920](https://github.com/arkwarden-io/arkwarden-import/actions/runs/47778073920) (Azure), show 0 of 1 for the merged environments. Both runs passed, but were counted by an earlier rule, under which a skipped check of an environment the import didn't have held against the others ([changed on 7 December](https://github.com/arkwarden-io/arkwarden-import/pull/106)). The rows and totals here keep what was uploaded.

The table on arkwarden.io counts the runs of 5 to 27 December: 2265 of 2265 (AWS), 1307 of 1308 (Azure) and 1468 of 1469 (Google Cloud). It leaves out the runs of 31 December until the site is next updated.

## Reproduce it yourself

On your own account, with a read-only identity:

1. Import into a scratch directory: `arkwarden-import <provider> --out ./out`, as in the [quickstart](quickstart.md).
2. Read the report: `.github/scripts/clean-plan-rate.sh record aws production ./out`, from a checkout of this repository, with `jq` installed. The arguments are the cloud, a name for what you imported, and the output directory. It prints the record above for your import.
3. Or read it by hand: in `./out/_reports/report.json`, add up `imported` over the `directories`, and over the ones whose `checks` have a `G3 plan` that `passed` and wasn't `skipped`.

To run the sandbox on your own accounts, see [the end-to-end tests](https://github.com/arkwarden-io/arkwarden-import/blob/main/e2e/README.md) for how each cloud's sandbox is set up. The sandbox creates and deletes real resources in the account it is given, so use one set aside for it.

Check a figure against its run: the commit and the provider and engine versions in each record say what was run, and the run's `report.md` lists every resource and every check.
