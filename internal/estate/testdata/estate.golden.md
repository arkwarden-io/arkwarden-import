# Unmanaged estate

Discover listed 18 resources: Terraform manages 4, another tool manages 2, and nothing manages 9 (coverage 26.7%). The cloud manages 2 itself and the selection file leaves 1 out by hand: neither counts.

Not every scope was listed in full: the listing of 2 of 3 is partial or can't be told, so what is missing from it is missing from these counts.

## Scopes

| Scope | Listed | Managed | Other IaC | Unmanaged | Cloud-managed | Left out | Coverage | Listing | Unlisted types |
|---|---|---|---|---|---|---|---|---|---|
| `aws/123456789012/eu-west-2` | 11 | 2 | 2 | 5 | 1 | 1 | 22.2% | partial | 2 |
| `aws/123456789012/global` | 4 | 1 | 0 | 2 | 1 | 0 | 33.3% | complete | 1 |
| `google/acme-prod/europe-west2` | 3 | 1 | 0 | 2 | 0 | 0 | 33.3% | unknown | - |

## Unmanaged by tier

| Critical | High | Medium | Low |
|---|---|---|---|
| 5 | 2 | 1 | 1 |

## Unmanaged by type

| Type | Tier | Unmanaged |
|---|---|---|
| `aws_iam_role` | critical | 1 |
| `aws_iam_user` | critical | 1 |
| `aws_kms_key` | critical | 1 |
| `aws_security_group` | critical | 1 |
| `google_service_account` | critical | 1 |
| `aws_s3_bucket` | high | 1 |
| `google_storage_bucket` | high | 1 |
| `aws_vpc` | medium | 1 |
| `aws_cloudwatch_log_group` | low | 1 |

## Ranking

The 6 highest of the 9 unmanaged resources, by score and kind, each scope in turn, then type and ID.

| # | Tier | Score | Type | Name | ID | Scope | Why |
|---|---|---|---|---|---|---|---|
| 1 | critical | 4 | `aws_iam_role` | `deploy-role` | `deploy-role` | `aws/123456789012/global` | `tier:iam` |
| 2 | critical | 4 | `google_service_account` | `ci` | `projects/acme-prod/serviceAccounts/ci@acme-prod.iam.gserviceaccount.com` | `google/acme-prod/europe-west2` | `tier:iam` |
| 3 | critical | 4 | `aws_iam_user` | `alice` | `alice` | `aws/123456789012/global` | `tier:iam` |
| 4 | critical | 4 | `aws_kms_key` | `alias/data` | `1234abcd-12ab-34cd-56ef-1234567890ab` | `aws/123456789012/eu-west-2` | `tier:keys` |
| 5 | critical | 4 | `aws_security_group` | `web` | `sg-0aaa` | `aws/123456789012/eu-west-2` | `tier:network_edge` |
| 6 | high | 3 | `aws_s3_bucket` | `acme-data` | `acme-data` | `aws/123456789012/eu-west-2` | `tier:data` |

## How to read this

- Coverage is what Terraform manages of what Terraform, another tool or nobody manages. What the cloud manages itself, such as a default VPC, and what the selection file leaves out by hand, are not counted.
- A resource ranks by its type, in this order: access, keys, networking that decides who can reach what, secrets, data, what runs code, queues and topics, other networking, audit trails and security services, logs and alarms, DNS, the rest. Within one of those it takes each scope in turn, so that a short ranking is not all of one cloud or account. Nothing about the resource's own settings is read.
- Only types the listing covers are here. "Unlisted types" counts the catalogue's types that the listing of a scope did not cover in full, so a high coverage of a partly listed scope is a guess.
