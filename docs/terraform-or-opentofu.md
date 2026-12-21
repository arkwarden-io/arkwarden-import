# Terraform or OpenTofu

ArkWarden Import runs one of them to generate configuration. Terraform is the default. Pass `--engine=tofu` for OpenTofu.

| | Terraform | OpenTofu |
|---|---|---|
| Flag | `--engine=terraform` (default) | `--engine=tofu` |
| Oldest release that works | 1.5 | 1.6 |
| Used if on `PATH` | Yes, if 1.5 or later | Yes, if 1.6 or later |
| Downloaded if missing | The newest 1.17 release, checked against HashiCorp's signed checksums | The newest 1.13 release, checked against the OpenTofu project's signed checksums |
| In the container image | A pinned Terraform | A pinned OpenTofu |
| Registry for providers and modules | `registry.terraform.io` | `registry.opentofu.org` |
| `removed` blocks, for `--regenerate` and `--remove-gone` | 1.7 | 1.10 |
| The `query` service (`--query-types`) | 1.14 or later | Not available: OpenTofu has no `terraform query` |
| `--imports-in-modules` | 1.16.1 or later | Ignored with a warning: OpenTofu allows import blocks in the root module only |

Notes:

- `--terraform-path` names a binary to use instead of either lookup. It must be 1.5 or later (Terraform) or 1.6 or later (OpenTofu).
- 1.17 and 1.13 are the releases ArkWarden Import is tested with: every pull request runs Terraform and, for Google, OpenTofu too, and each night every cloud runs with OpenTofu. The oldest releases, Terraform 1.5 and OpenTofu 1.6, run the Google round trip (import, then a plan of every generated resource with no changes) each night, so that a feature of the generated configuration that needs a newer release is seen there. A Terraform or OpenTofu you install yourself may be newer.
- A downloaded engine is kept in ArkWarden Import's cache directory and reused. See [Troubleshooting](troubleshooting.md#terraform-cant-be-found-or-downloaded) if the download fails.
- The generated roots plan with either engine. A root's `versions.tf` sets `required_version` from the features its configuration uses, so a root that needs `removed` blocks requires 1.10 or later there.
- The tool you used is recorded in the report (`engine`).
