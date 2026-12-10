# Example policies

Three policies for `arkwarden-import discover --policy` and `arkwarden-import policy`, to copy and edit. Each is Rego in `package inventory`, judges the entries of a selection file (see [Policy before import](https://arkwarden-io.github.io/arkwarden-import/usage/#policy-before-import)) and makes no cloud call.

| Directory | Enforces |
| --- | --- |
| `tags/` | An `env` tag is required (`deny`, rule `required-tag`); `cost-centre` is wanted (`warn`, rule `wanted-tag`). |
| `region/` | A selected resource is in an approved region (`deny`, rule `approved-region`): on AWS and Google Cloud, the last part of its scope, such as `eu-west-2`. Azure scopes name a subscription and resource group, not a location, so Azure entries are not judged; nor are global resources and entries without a scope. |
| `owner/` | An `owner`, `Owner`, `team` or `Team` tag is required (`deny`, rule `owner-tag`); one whose value is a placeholder such as `TBD` warns (`owner-placeholder`). |

Every rule starts from `input.resource.include`, which only a selection entry has, so the policies do nothing when another gate runs them on generated Terraform, and from an entry's tags being read: a resource whose `unread` lists `tags` is skipped, not failed. Edit the sets at the top of each file (`required_tags`, `approved_regions`, `owner_keys`) to your own.

```sh
arkwarden-import discover aws --services=s3 --regions=eu-west-2 --policy=examples/policies/tags --policy=examples/policies/owner
```

Each directory has Rego tests in `*_test.rego`. Run them one directory at a time, with [conftest](https://www.conftest.dev/):

```sh
conftest verify --policy examples/policies/tags --namespace inventory
```

`go test ./internal/policycheck` runs them too, and judges a small selection file with all three together; both skip when conftest isn't on `PATH`.
