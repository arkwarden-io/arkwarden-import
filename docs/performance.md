# Performance

This page says how long an import takes on a large estate, how much memory it needs, where the time goes, and which options change it. The numbers were measured on AWS estates of 1,000, 2,500 and 5,000 resources, in an emulator. Azure and Google Cloud were not measured, and nothing here was measured against a real account, so read [What the numbers don't say](#what-the-numbers-dont-say) before relying on them.

## What was measured

| | |
|---|---|
| Machine | Linux on arm64, 8 CPUs, 15 GiB of RAM, with the emulator, Terraform and ArkWarden Import all on it |
| Software | ArkWarden Import built from commit `db70229`; Terraform 1.16.6; `hashicorp/aws` 6.73.0, the release ArkWarden Import pins; [Floci](https://github.com/floci-io/floci) 2.5.0 in Docker |
| Options | The defaults, with `--all --allow-partial --regions=us-east-1 --services=vpc,subnet,sg,s3,iam,sqs,sns` |
| Estate | One account and region, seeded into an empty emulator by [`TestAWSScale`](https://github.com/arkwarden-io/arkwarden-import/blob/main/e2e/scale_aws_test.go), which reaches the emulator at `127-0-0-1.nip.io` so that the S3 buckets import |

Of every 100 resources in the estate's nominal size, 18 are IAM roles, 20 subnets, 15 queues, 15 topics, 14 security groups, 5 S3 buckets and 2 VPCs. At 1,000 that is 180 roles, 203 subnets, 150 queues, 150 topics, 142 security groups, 50 buckets and 21 VPCs, which ArkWarden Import lists as 896 resources; it then adds three resources to each bucket (ownership controls, public access block and encryption configuration) and discovers 1,046. The sizes below are the nominal ones, with what ArkWarden Import discovered in brackets.

Each time is the wall clock of one run, from the log ArkWarden Import writes, which starts when ArkWarden Import starts. Each size was run once, except 2,500, which was run twice, with 834 and 836 seconds; the first run is the one in the tables, and the times of each root come from the second. Memory is the sum of the resident memory of ArkWarden Import and every process under it (Terraform and its provider), sampled every 250 ms; the memory of ArkWarden Import alone and the provider's, the largest process, are the peaks of each.

## Results

| Estate (discovered) | `discover` | `import` | Imported | Listing | `generate-config` | Plans up to the snapshot | Tidy-up and gate | Memory, all processes | Memory, ArkWarden Import alone | Memory, the provider | Cloud API calls |
|---|---|---|---|---|---|---|---|---|---|---|---|
| 1,000 (1,046) | 7 s | 6 min 8 s | 1,042 | 7 s | 16 s | 2 min 59 s | 2 min 45 s | 1.9 GiB | 0.4 GiB | 0.7 GiB | 15,798 |
| 2,500 (2,606) | 19 s | 13 min 54 s | 2,602 | 21 s | 45 s | 6 min 36 s | 6 min 12 s | 2.3 GiB | 0.4 GiB | 1.5 GiB | 31,375 |
| 5,000 (5,206) | 38 s | 34 min 11 s | 5,202 | 41 s | 1 min 2 s | 20 min 58 s | 11 min 30 s | 3.6 GiB | 0.5 GiB | 2.8 GiB | 62,656 |

Against the numbers published before, which were measured on commit `cbe5079`, with the S3 buckets left out:

| Estate | `import` before | `import` now | Faster | For each discovered resource, before | For each discovered resource, now |
|---|---|---|---|---|---|
| 1,000 | 9 min 51 s | 6 min 8 s | 1.6 times | 0.57 s | 0.35 s |
| 2,500 | 42 min 16 s | 13 min 54 s | 3.0 times | 0.97 s | 0.32 s |
| 5,000 | 2 h 37 min 42 s | 34 min 11 s | 4.6 times | 1.8 s | 0.39 s |

- **`discover`** only lists. It makes 231 API calls at 1,000, 535 at 2,500 and 1,041 at 5,000, the same as before: one for each bucket and one for each topic, which has its subscriptions listed, and about 40 more.
- **Listing** lists everything, asks each S3 bucket about its configuration, and works out the roots. It is limited by `--rate-limit`, 20 requests a second by default.
- **`generate-config`** is Terraform generating the first configuration of each root, added up over the roots.
- **The plans up to the snapshot** are the plans that read every resource from the cloud, then the import of the root into a private snapshot, added up over the roots. **The tidy-up and gate** are the rest of the import: the plans against the snapshot that tidy the configuration, and the verification gate. The harness now times the tidy-up and gate of each root and adds them up (`verify_s`); the times in the tables come from before that, so they are what is left of the `import` time after the other three, which also holds the start-up and the time between roots.
- **API calls** are every call ArkWarden Import and Terraform made, counted by a proxy in front of the emulator: 12.0 for each discovered resource at 2,500 and 5,000, and 15.1 at 1,000. The 1,000 run imported its region root of 862 resources into the snapshot twice (the log says "imported 862 resources again, for the provider configuration the tidy steps changed"), and so did the 2,500 run without the split, which also made 15.1 for each resource. The split runs didn't.
- **Imported** resources were all but 4 at every size: 1,042 of 1,046, 2,602 of 2,606 and 5,202 of 5,206, and all three runs ended with exit code 0. The S3 buckets are in. The 4 left out are Floci's default VPC and its 3 default subnets, which ArkWarden Import discovers and excludes. The earlier runs ended with exit code 3, as every bucket was left out.
- **Floci** itself used 62 MiB after the 1,000 run, 90 MiB after the 2,500 run and 185 MiB after the 5,000 run.
- **Memory** is higher than before, 1.9, 2.3 and 3.6 GiB against 1.4, 1.8 and 2.7 GiB, now that the buckets are imported too. Terraform plans one root at a time, and its provider is the biggest process; ArkWarden Import itself uses 0.4 to 0.5 GiB.
- **The CPUs are mostly idle.** The runs used 1.9 to 2.0 of the 8 CPUs on average (user and system time over the wall clock).

### What changed

- **Module moves are batched.** Roles in a module call used to move into the snapshot one at a time, with `terraform state mv`, which was 45% to 55% of the whole run. They now move together. The IAM root of the 1,000 estate took 82 s for its 180 roles, where it took 5 min 23 s; at 5,000 it took 4 min 22 s for 900 roles, where it took 1 h 28 min 48 s.
- **A big region root is split by service.** With the default layout, a root of more than `--split-threshold` resources (1,500 by default) goes by service, in a root for each. The 2,500 and 5,000 estates have 2,152 and 4,302 resources in the region, so they ran as 7 roots: the IAM root and 6 of the region. The 1,000 estate has 862 and stays in 2 roots.
- **The buckets import.** The harness reached the emulator at an IP address, from which the provider can't build the host name it reads a bucket's tags at, so every bucket was left out. It now uses `127-0-0-1.nip.io`. At 1,000 the region root, which holds the buckets, took 4 min 39 s, against 3 min 38 s before.

The effect of the split, on the 2,500 estate, one run with `--split-threshold=0` against the first run with the default:

| 2,500 (2,606) | `import` | Listing | `generate-config` | Plans up to the snapshot | Tidy-up and gate | Roots | Memory, all processes | Cloud API calls |
|---|---|---|---|---|---|---|---|---|
| `--split-threshold=0` | 22 min 38 s | 21 s | 29 s | 15 min 51 s | 5 min 58 s | 2 | 2.9 GiB | 39,397 |
| The default | 13 min 54 s | 21 s | 45 s | 6 min 36 s | 6 min 12 s | 7 | 2.3 GiB | 31,375 |

Without the split the import is 63% slower and makes 8,022 more API calls, mostly 4,500 more to S3, 1,500 each more to SNS and SQS and 552 more to EC2. The whole gain is in the plans up to the snapshot, which took 2.4 times as long. The tidy-up and gate took about the same, and `generate-config` took longer with the split, 45 s against 29 s, as it runs once for each of the 7 roots.

### Where the time goes

The time of each root, from the logs of the second 2,500 run and of the 5,000 run, from when ArkWarden Import starts generating the root to when it starts the next. The IAM root is the global one; the others are the region's, one for each service:

| Root | Resources at 2,500 | Time | For each resource | Resources at 5,000 | Time | For each resource |
|---|---|---|---|---|---|---|
| IAM | 450 | 2 min 17 s | 0.30 s | 900 | 4 min 22 s | 0.29 s |
| S3 | 500 | 2 min 50 s | 0.34 s | 1,000 | 5 min 49 s | 0.35 s |
| Security groups | 352 | 59 s | 0.17 s | 702 | 1 min 18 s | 0.11 s |
| SNS | 375 | 2 min 32 s | 0.40 s | 750 | 8 min 9 s | 0.65 s |
| SQS | 375 | 39 s | 0.10 s | 750 | 48 s | 0.06 s |
| Subnets | 500 | 3 min 39 s | 0.44 s | 1,000 | 12 min 21 s | 0.74 s |
| VPCs | 50 | 40 s | 0.79 s | 100 | 43 s | 0.43 s |

- **A root costs about 40 seconds whatever it holds.** The smallest roots, 50 VPCs and 375 queues, took 40 s and 39 s, and the 100 VPCs 43 s. That is why a split pays only when the roots it splits are large.
- **Subnets and SNS topics are the slow ones.** They are 1,750 of the 5,202 resources of the 5,000 run, and took 20 min 30 s of its 34 min 11 s, 60%.
- **Terraform's own `generate-config` is a small part:** 16 s at 1,000, 45 s at 2,500 and 62 s at 5,000 in all. The time is in the plans that follow it.

### Where the growth is still more than linear

The time for each discovered resource is 0.35 s at 1,000, 0.32 s at 2,500 and 0.39 s at 5,000. From 1,000 to 2,500 it fell, where the split kept the roots small. From 2,500 to 5,000 it rose: twice the resources took 2.5 times as long, and the plans up to the snapshot took 3.2 times as long (6 min 36 s to 20 min 58 s).

- **The roots of one service grow faster than their size.** The subnets' time for each resource rose by 69%, from 500 to 1,000 subnets, and the SNS topics' by 61%, from 375 to 750. The split goes by service and no further, so a service of a thousand resources or more stays in one root, and would pay this.
- **The IAM, S3, SQS and security group roots grow linearly or better,** so what is left is the roots of subnets and SNS topics.
- **Beyond 5,000 resources, and for a service of more than 1,000 resources in one root, nothing was measured,** so nothing is said of how they scale.

## Size of the documents sent to the Cloud

`action/control-plane.sh` refuses to send a document of more than 2 MB gzipped or 64 MB plain (`max_gzip_bytes` and `max_plain_bytes`), until the Cloud's session answer sets the limits of the organisation's plan. An inventory once unpacked may be 8 MB on Free, 24 MB on Team, 48 MB on Business and 64 MB on Enterprise. `TestDocumentsOfAFiveThousandResourceEstateFitTheUploadCaps` and `TestOCSFInventorySizeWithManyTags` in `internal/export` build the documents of a synthetic 5,000-resource estate (ARNs for IDs, a name and five tags each; no cloud and no cost) and measure them (`go test ./internal/export -run 'FiveThousand|ManyTags' -v`):

| Document | Plain | Gzipped |
|---|---|---|
| `ocsf-inventory`, 5 tags to a resource | 10.1 MB | 138 KB |
| `ocsf-inventory`, 20 tags to a resource | 19.5 MB | 224 KB |
| `inventory` | 2.5 MB | 51 KB |
| `graph` | 0.7 MB | 17 KB |
| `run` | under 1 KB | under 1 KB |

The gzipped cap is no limit: the largest document is 11% of it. The plain cap is the one to watch. The OCSF inventory is about 2 KB for a resource with five tags and 3.9 KB with twenty, so each plan takes about this many resources:

| Plan | Plain limit | Five tags | Twenty tags |
|---|---|---|---|
| Free | 8 MB | 4,000 | 2,000 |
| Team | 24 MB | 12,000 | 6,000 |
| Business | 48 MB | 24,000 | 12,000 |
| Enterprise | 64 MB | 32,000 | 16,000 |

## Tuning

The first row was measured on the 2,500-resource estate, as above. The others were measured on the 1,000-resource estate, one run each, on commit `cbe5079`, which is before module moves were batched and before the split, so they were not repeated and may differ now. The default run of that time took 591 and 597 seconds.

| Option | `import` | What it changes |
|---|---|---|
| `--split-threshold=0` | 22 min 38 s, against 13 min 54 s | One root for the region instead of one for each service, at 2,500 resources: 63% slower, as above |
| `--services=sqs,sns` (300 of the 1,046) | 1 min 26 s | Only those services are listed, generated and checked: 14% of the time, and 2,561 API calls instead of 11,842 |
| `--rate-limit=200` | 9 min 13 s | The listing and the bucket checks take 4 s instead of 50 s. A `discover` of 5,000 resources took 4.5 s instead of 50 s. AWS limits calls per API and account, so raise it as far as your account's limits allow |
| `--engine-parallelism=30` | 9 min 56 s | Nothing: within the 591 to 597 s of the two default runs |

- **Scope what you import.** `--services`, `--skip`, `--tag`, `--where` and `--id` (see [Usage](usage.md#filtering)) cut the work in proportion, since every plan reads only what is in scope. `arkwarden-import discover` first, then a selection file, lets you import a few services at a time.
- **Raise `--rate-limit`** when listing is slow and your account's API limits allow it. It does nothing for Terraform's reads, which have their own limits.
- **Leave the split on.** A region with more than 1,500 resources goes by service by itself. Terraform plans a root as one graph, so a root that is too large is slow; ArkWarden Import warns when one has more than 2,000 resources. A `--layout` of your own is never split.
- **`--engine-parallelism`** didn't help at 1,000 resources on this machine. Against a real API, where each read waits for a response, it may; that wasn't measured.
- **Run regions and accounts together** with `--parallel` (see [Running in parallel](usage.md#running-in-parallel)). These estates had one region, so it wasn't measured here.
- **Import what is new with `--incremental`**, and resume a failed run with `--resume`, instead of importing everything again (see [Usage](usage.md#day-to-day)). Neither was measured here.

## What the numbers don't say

- **The emulator isn't AWS.** Floci runs on the same machine, in memory, so a request returns in a millisecond or so, and it never throttles. A real account adds the network round trip to every call, and AWS throttles. Most of an import is Terraform's provider reading each resource for each plan, so an import on a real account takes longer, by an amount these numbers can't say. They are what ArkWarden Import and Terraform cost on this machine, with the cloud out of the way.
- **Only AWS, one region, seven services.** Other services have other per-resource costs, as the table of roots shows: subnets and SNS topics cost several times what queues do. Azure and Google Cloud have their own listers; the Azure emulator lacks Resource Graph, so its listing can't be measured this way. Terraform was the engine throughout, not OpenTofu.
- **One run of each size,** except 2,500, which was run twice and agreed within 1%. The time of each root comes from one run.
- **The split of the time into phases is approximate.** The harness times the plans up to the snapshot of each root, and where each root ends, from the log, and the tidy-up and gate in the tables is what was left of the `import` time, which is exact only for the runs with one root in each group, the 1,000 estate and the `--split-threshold=0` run. A new run adds the roots' tidy-up and gate up, so the listing, `generate-config`, the plans up to the snapshot and the tidy-up and gate add up to the wall clock, within a second or so of start-up.
- **No extrapolation.** The sizes between and beyond the ones measured are not estimated here.

## Reproducing the numbers

[`scripts/scale-aws.sh`](https://github.com/arkwarden-io/arkwarden-import/blob/main/scripts/scale-aws.sh) runs the measurements. It needs Docker, Go and Terraform, starts a fresh Floci for each size, seeds the estate, runs [`TestAWSScale`](https://github.com/arkwarden-io/arkwarden-import/blob/main/e2e/scale_aws_test.go) (behind the `scale` build tag) and appends one JSON line for each run to `scale-results/results.jsonl`. It only talks to `localhost`, except that the harness resolves `127-0-0-1.nip.io`, which needs DNS; without it the harness keeps the IP address and the buckets are left out. CI doesn't run it.

```sh
scripts/scale-aws.sh 1000 2500 5000
SCALE_RUNS=import SCALE_ARGS=--split-threshold=0 SCALE_OUT=scale-results-nosplit SCALE_LABEL=split-off scripts/scale-aws.sh 2500
```

| Variable | Default | What it sets |
|---|---|---|
| `SCALE_OUT` | `./scale-results` | Where the results and the logs go. Give each variant its own, as `log-<size>-<run>.txt` is overwritten by the next run of the same size |
| `SCALE_RUNS` | `discover,import` | The runs for each size, in order: `discover`, `discover-rate` (with `--rate-limit=200`), `import`, `scoped` (`--services=sqs,sns`) and `resume` (the import again, after `import`) |
| `SCALE_ARGS` | none | Flags for the import runs |
| `SCALE_LABEL` | none | A label for the results |
| `SCALE_BIN` | built here | An ArkWarden Import binary built with the `aws` tag |
| `SCALE_NAME` | `arkwarden-import-scale-floci-<pid>` | The name of the Floci container. The default has the script's process id in it, so two runs on one machine don't stop each other's emulator |
| `SCALE_PORT` | a free port | The host port of Floci. Unset, Docker picks a free one each time the emulator starts |
| `SCALE_WARM` | `1` | `0` skips the warm-up import that downloads the AWS provider into the plugin cache, which would otherwise count in the first run |

Each line of `results.jsonl` has the wall clock, the phases, the peak memory, the requests by service and the plans by step. `log-<size>-<run>.txt` has what ArkWarden Import logged, with the time of each line. A 5,000-resource import takes over half an hour, and the machine needs several GiB of RAM free.
