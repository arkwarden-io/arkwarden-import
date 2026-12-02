# Performance

This page says how long an import takes on a large estate, how much memory it needs, where the time goes, and which options change it. The numbers were measured on AWS estates of 1,000, 2,500 and 5,000 resources, in an emulator. Azure and Google Cloud were not measured, and nothing here was measured against a real account, so read [What the numbers don't say](#what-the-numbers-dont-say) before relying on them.

## What was measured

| | |
|---|---|
| Machine | Linux on arm64, 8 CPUs, 15 GiB of RAM, with the emulator, Terraform and infraharvest all on it |
| Software | infraharvest built from commit `cbe5079`; Terraform 1.16.6; `hashicorp/aws` 6.73.0, the release infraharvest pins; [Floci](https://github.com/floci-io/floci) 2.5.0 in Docker |
| Options | The defaults, with `--all --allow-partial --regions=us-east-1 --services=vpc,subnet,sg,s3,iam,sqs,sns` |
| Estate | One account and region, seeded into an empty emulator by [`TestAWSScale`](https://github.com/IgnatG/infraharvest/blob/main/e2e/scale_aws_test.go) |

Of every 100 resources in the estate's nominal size, 18 are IAM roles, 20 subnets, 15 queues, 15 topics, 14 security groups, 5 S3 buckets and 2 VPCs. At 1,000 that is 180 roles, 203 subnets, 150 queues, 150 topics, 142 security groups, 50 buckets and 21 VPCs, which infraharvest lists as 896 resources; it then adds three resources to each bucket (ownership controls, public access block and encryption configuration) and discovers 1,046. The sizes below are the nominal ones, with what infraharvest discovered in brackets.

Each time is the wall clock of one run, from the log infraharvest writes, which starts when infraharvest starts. Each size was run once, except 1,000, which was run twice, with 591 and 597 seconds. Memory is the sum of the resident memory of infraharvest and every process under it (Terraform and its provider), sampled every 250 ms; the memory of infraharvest alone and the provider's, the largest process, are the peaks of each.

## Results

| Estate (discovered) | `discover` | `import` | Before the first root | The IAM root | The region root | Memory, all processes | Memory, infraharvest alone | Memory, the provider | Cloud API calls |
|---|---|---|---|---|---|---|---|---|---|
| 1,000 (1,046) | 10 s | 9 min 51 s | 50 s | 5 min 23 s | 3 min 38 s | 1.4 GiB | 0.3 GiB | 0.6 GiB | 11,842 |
| 2,500 (2,606) | 25 s | 42 min 16 s | 2 min 5 s | 22 min 50 s | 17 min 21 s | 1.8 GiB | 0.5 GiB | 1.1 GiB | 29,516 |
| 5,000 (5,206) | 50 s | 2 h 37 min 42 s | 4 min 10 s | 1 h 28 min 48 s | 1 h 4 min 44 s | 2.7 GiB | 0.8 GiB | 2.0 GiB | 58,972 |

- **`discover`** only lists. It makes 231 API calls at 1,000, 535 at 2,500 and 1,041 at 5,000: one for each bucket and one for each topic, which has its subscriptions listed, and about 40 more.
- **Before the first root** lists everything, then asks each S3 bucket about its configuration, and works out the roots. It is limited by `--rate-limit`, 20 requests a second by default.
- **The IAM root** holds the IAM roles, which are global, and is generated first. **The region root** holds the rest. They run one after the other, as the region's roots refer to the global ones.
- **API calls** are every call infraharvest and Terraform made, counted by a proxy in front of the emulator: 11.3 for each discovered resource at every size. Most are Terraform's provider reading each resource again for each plan (see [Where the time goes](#where-the-time-goes)).
- **Time for each discovered resource** grows with the size: 0.57 s at 1,000, 0.97 s at 2,500 and 1.8 s at 5,000.
- **Imported** resources were 992 of the 1,046, 2,477 of the 2,606 and 4,952 of the 5,206. All the S3 buckets were left out, 50, 125 and 250, because of how the harness reached Floci, and the runs ended with exit code 3, as `--allow-partial` allows; see [What the numbers don't say](#what-the-numbers-dont-say).
- **Floci** itself used 60 MiB after the 1,000 run, 98 MiB after the 2,500 run and 460 MiB after the 5,000 run.

### Where the time goes

Terraform runs 15 plans for these two roots: for each root, one that generates the configuration (`generate`), one after the tidy-up that comes first (`prepare`), one after the repairs (`repair`), one that imports every resource into a private snapshot (`snapshot`), then up to three while the configuration is tidied (`tidy`) and one for the verification gate (`gate`). The first four read every resource from the cloud, the others read the snapshot. The region root, which holds most of the resources:

| | 1,000 | 2,500 | 5,000 |
|---|---|---|---|
| Resources in the root | 862 | 2,152 | 4,302 |
| `plan -generate-config-out` | 9 s | 19 s | 50 s |
| The plans up to the snapshot | 2 min 45 s | 15 min 28 s | 59 min 49 s |
| The tidy-up and the verification gate, against the snapshot | 45 s | 1 min 33 s | 4 min 5 s |
| The plans up to the snapshot, for each resource | 0.19 s | 0.43 s | 0.83 s |

- **Terraform's own `generate-config` is a small part.** Plain `terraform plan -generate-config-out` on the import blocks that stay in the root took 5 seconds for 812 resources, 10 seconds for 2,027 and 24 seconds for 4,052. The plan ended with errors on the emulator's SNS topics (`expected signature_version to be in the range (1 - 2), got 0`), so these are lower bounds. The time is in the plans that follow it.
- **The plans cost more for each resource as the root grows.** The span up to the snapshot took 0.19 s for each resource of the 862 of the 1,000 run, 0.43 s for the 2,152 of the 2,500 run and 0.83 s for the 4,302 of the 5,000 run, so it roughly doubles with each doubling of the root, and a larger estate takes more than proportionally longer. infraharvest warns when a root has more than 2,000 resources. See [`--layout`](#tuning).
- **IAM roles are slow when they go into modules.** More than ten roles in a module call are moved into the snapshot one at a time, with `terraform state mv`: the log says the one plan that would move them all also plans an update to the role, which infraharvest refuses to apply. That is 267 s of the IAM root's 323 at 1,000 resources, 1.5 s for each of the 180 roles; 21 minutes of its 22 min 50 s for 450 roles at 2,500, 2.9 s each; and 86 minutes of its 88 for 900 roles at 5,000, 5.8 s each. It is 45%, 51% and 55% of the whole run. `--modules=none` avoids it (see below).
- **Memory stays low.** The whole run used 1.4 GiB at 1,000 resources, 1.8 GiB at 2,500 and 2.7 GiB at 5,000: Terraform plans one root at a time, and its provider is the biggest process. infraharvest itself uses 0.3 to 0.8 GiB.
- **The CPUs are mostly idle.** The runs used 1.5 to 1.7 of the 8 CPUs on average (user and system time over the wall clock).

## Tuning

Each of these was measured on the 1,000-resource estate, against its 591 and 597 seconds, on one run each, unless it says otherwise.

| Option | `import` | What it changes |
|---|---|---|
| `--services=sqs,sns` (300 of the 1,046) | 1 min 26 s | Only those services are listed, generated and checked: 14% of the time, and 2,561 API calls instead of 11,842 |
| `--modules=none` | 5 min 13 s | No resource moves into a module, so the IAM roles skip the one-at-a-time moves: 47% faster, and 11,300 API calls. At 2,500 resources it took 21 min 7 s instead of 42 min 16 s, 50% faster |
| `--rate-limit=200` | 9 min 13 s | The listing and the bucket checks take 4 s instead of 50 s. A `discover` of 5,000 resources took 4.5 s instead of 50 s. AWS limits calls per API and account, so raise it as far as your account's limits allow |
| `--engine-parallelism=30` | 9 min 56 s | Nothing: within the 591 to 597 s of the two default runs |
| `--layout={out}/{provider}/{account}/{region}/{service}/` | 11 min 8 s | A root for each service, 7 roots instead of 2. It is 13% slower at 1,000 resources, where no root is large, because each root pays for its own plans. At 2,500 resources with `--modules=none` it took 12 min 10 s against 21 min 7 s with the two roots, 42% faster; 2,500 with modules and the layout wasn't measured |

- **Scope what you import.** `--services`, `--skip`, `--tag`, `--where` and `--id` (see [Usage](usage.md#filtering)) cut the work in proportion, since every plan reads only what is in scope. `infraharvest discover` first, then a selection file, lets you import a few services at a time.
- **Raise `--rate-limit`** when listing is slow and your account's API limits allow it. It does nothing for Terraform's reads, which have their own limits.
- **Leave out modules** with `--modules=none` for a large IAM estate, if you don't want the roles in modules. The output is then a root of resources.
- **Split a large root.** The plans get slower for each resource as a root grows (see above). A layout with `{service}` makes a root for each service; that costs a fixed amount for each root, so it only paid when the roots it split were large.
- **`--engine-parallelism`** didn't help at 1,000 resources on this machine. Against a real API, where each read waits for a response, it may; that wasn't measured.
- **Run regions and accounts together** with `--parallel` (see [Running in parallel](usage.md#running-in-parallel)). These estates had one region, so it wasn't measured here.
- **Import what is new with `--incremental`**, and resume a failed run with `--resume`, instead of importing everything again (see [Usage](usage.md#day-to-day)). Neither was measured here.

## What the numbers don't say

- **The emulator isn't AWS.** Floci runs on the same machine, in memory, so a request returns in a millisecond or so, and it never throttles. A real account adds the network round trip to every call, and AWS throttles. Most of an import is Terraform's provider reading each resource for each plan, so an import on a real account takes longer, by an amount these numbers can't say. They are what infraharvest and Terraform cost on this machine, with the cloud out of the way.
- **The S3 buckets weren't imported.** The harness reached Floci at `http://127.0.0.1`. The AWS provider reads a bucket's tags from S3 Control at `<account ID>.<endpoint host>`, which for an IP address is `000000000000.127.0.0.1`, and that name doesn't resolve, so its read of every bucket failed and Terraform generated no configuration for it; the import then left each bucket out, with "Configuration for import target does not exist" in `rejected.hcl`, which hides the error. It is the measuring setup, not Floci: with an endpoint whose subdomains resolve to the machine the buckets import. The harness now reaches Floci at `127-0-0-1.nip.io`, which needs DNS, but the numbers here were measured before that, so they are those of an import without the buckets, though the buckets' listing and configuration checks are in the API calls. The 4 other resources of each run are Floci's default VPC and its 3 default subnets, which infraharvest discovers and excludes (the report says "part of the default VPC, which AWS creates in every region"; the log doesn't).
- **Only AWS, one region, seven services.** Other services have other per-resource costs, and Azure and Google Cloud have their own listers; the Azure emulator lacks Resource Graph, so its listing can't be measured this way. Terraform was the engine throughout, not OpenTofu.
- **One run of each size,** except 1,000, which was run twice and agreed within 1%.
- **No extrapolation.** The sizes between and beyond the ones measured are not estimated here.

## Reproducing the numbers

[`scripts/scale-aws.sh`](https://github.com/IgnatG/infraharvest/blob/main/scripts/scale-aws.sh) runs the measurements. It needs Docker, Go and Terraform, starts a fresh Floci for each size, seeds the estate, runs [`TestAWSScale`](https://github.com/IgnatG/infraharvest/blob/main/e2e/scale_aws_test.go) (behind the `scale` build tag) and appends one JSON line for each run to `scale-results/results.jsonl`. It only talks to `localhost`. CI doesn't run it.

```sh
scripts/scale-aws.sh 1000 2500 5000
SCALE_RUNS=import SCALE_ARGS=--modules=none SCALE_LABEL=modules-none scripts/scale-aws.sh 1000
```

| Variable | Default | What it sets |
|---|---|---|
| `SCALE_OUT` | `./scale-results` | Where the results and the logs go |
| `SCALE_RUNS` | `discover,import` | The runs for each size, in order: `discover`, `discover-rate` (with `--rate-limit=200`), `import`, `scoped` (`--services=sqs,sns`) and `resume` (the import again, after `import`) |
| `SCALE_ARGS` | none | Flags for the import runs |
| `SCALE_LABEL` | none | A label for the results |
| `SCALE_BIN` | built here | An infraharvest binary built with the `aws` tag |
| `SCALE_WARM` | `1` | `0` skips the warm-up import that downloads the AWS provider into the plugin cache, which would otherwise count in the first run |

Each line of `results.jsonl` has the wall clock, the phases, the peak memory, the requests by service and the plans by step. `log-<size>-<run>.txt` has what infraharvest logged, with the time of each line. A 5,000-resource import takes hours, and the machine needs several GiB of RAM free.
