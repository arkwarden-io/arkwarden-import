# Clean-plan rate

The clean-plan rate is the share of the resources ArkWarden Import imported whose generated Terraform plans with no changes. It is the claim the tool rests on, said as a number you can check, for each cloud and provider version.

There are no recorded runs yet, so this page publishes no figure. When there are, they are published per cloud and provider version, with the versions of Terraform or OpenTofu and the commit each run used. A figure with no run behind it would be worth nothing, so none is written here by hand.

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

## Reproduce it yourself

On your own account, with a read-only identity:

1. Import into a scratch directory: `arkwarden-import <provider> --out ./out`, as in the [quickstart](quickstart.md).
2. Read the report: `.github/scripts/clean-plan-rate.sh record aws production ./out`, from a checkout of this repository, with `jq` installed. The arguments are the cloud, a name for what you imported, and the output directory. It prints the record above for your import.
3. Or read it by hand: in `./out/_reports/report.json`, add up `imported` over the `directories`, and over the ones whose `checks` have a `G3 plan` that `passed` and wasn't `skipped`.

To run the sandbox on your own accounts, see [the end-to-end tests](https://github.com/arkwarden-io/arkwarden-import/blob/main/e2e/README.md) for how each cloud's sandbox is set up. The sandbox creates and deletes real resources in the account it is given, so use one set aside for it.

Check a figure against its run: the commit and the provider and engine versions in each record say what was run, and the run's `report.md` lists every resource and every check.
