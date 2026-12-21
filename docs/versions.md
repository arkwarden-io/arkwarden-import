# Provider and Terraform releases

ArkWarden Import pins each generated root to a provider release, and downloads Terraform or OpenTofu when none new enough is installed. Two rules limit which releases it chooses: a hold on HashiCorp releases published after a breach, and a minimum release age.

## The hold on HashiCorp releases

On 5 December 2026 two HashiCorp bot accounts pushed workflows that stole secrets from the CI of HashiCorp's AWS, AzureRM and Google provider repositories, and others, apparently including the key that signs every HashiCorp release and the token that syncs the Terraform Registry. No tampered release was found. The risk is the next release: it could be correctly signed and hostile.

Until HashiCorp confirms it has rotated those keys, ArkWarden Import chooses only HashiCorp releases published before 5 December 2026:

| Product | Last release it uses |
|---|---|
| `hashicorp/aws` | 6.75.0; the import keeps it below 6.74.0 anyway (see [Provider errors](provider-errors.md)) |
| `hashicorp/azurerm` | 5.16.0; the import keeps it below 5.16.0 anyway (see [Provider errors](provider-errors.md)) |
| `hashicorp/google`, `hashicorp/google-beta` | 8.12.0 |
| `hashicorp/hcp` | 0.115.0 |
| Terraform (the one it downloads, or finds in its cache) | 1.17.3 |
| Any other `hashicorp/*` provider | The newest release the registry dates before 5 December; if the registry's release dates can't be read, or give a release no date, that release isn't chosen, and with none to choose the import stops (see below) |

If the Terraform Registry's release dates for a `hashicorp/*` provider that isn't in the table can't be read (the registry is down, or it is the OpenTofu registry, which has none), the import can't tell its releases from those published after the breach, so it stops with an error instead of choosing one. Retry, pin the release yourself in the root's `versions.tf`, or pass `--lift-hashicorp-hold`. The providers in the table need no dates: the table alone holds them.

The hold applies in two places. While the import runs Terraform, it bounds what `terraform init` can choose: for each `init` of a root the import writes an override file, `zz_arkwarden_hold_override.tf`, whose `required_providers` entries Terraform merges over the root's own, and removes it when the init is done (also when the init fails). The override is never part of the root's files or of the output, and the `versions.tf` the import writes keeps your constraint, or the repository's that `--match` reads, exactly as written. In what the import writes itself, the hold shows in the constraints it chooses (see below): it adds `<= <last release>` to those, and to nothing you wrote.

The override bounds the HashiCorp providers that only the root's modules require, and those a resource implies without a `required_providers` entry, with `<= <last release>`. It reads local modules where they are, and runs `terraform get`, which installs modules and no provider, to read registry and git ones. A module it can't read (JSON configuration, a source that isn't a literal, a module `terraform get` didn't install) stops the import instead of leaving its providers unbounded.

A constraint in the root's `required_providers` for a HashiCorp provider, such as `>= 5.0` or `~> 6.0`, gets `, <= <last release>` added in the override, so init can't choose a release after the breach; an exact pin at or below that release, or a range that already stops there, needs none. A constraint that then admits no release (`~> 7.0`, or a pin above the last release) stops the import with an error that names `--lift-hashicorp-hold`. A root with an `override.tf` or `*_override.tf` that sets `required_providers` stops the import as well, as the hold's override would be merged over it. Providers that only the state records, with no requirement in any module, aren't bounded: add a requirement for them.

A Terraform you installed yourself is used as it is. OpenTofu and providers of other publishers aren't held.

The generated roots keep the hold after the run: every HashiCorp provider's `required_providers` constraint that the import chooses ends with `<= <last release>`, such as `version = "~> 8.12, <= 8.12.0"`, so a later `terraform init` by you or your CI can't install a newer release either. A constraint you wrote, or one taken from the repository `--match` reads, is written out as it is. The `bootstrap` root's provider ranges stop there too. A root that already exists keeps working: with `--incremental`, and when a root is generated again over a lock file, the constraint that matches the lock file's release, such as `~> 6.30`, ends with `<= 6.75.0`, the newer of the last release and the locked one, so `init` accepts the lock and can't install a held release. When a newer release was skipped, the log says which and why (`hashicorp/aws 6.76.0: skipped, newer than 6.75.0, the last release before the 5 December 2026 HashiCorp CI breach`), and the report says the provider is held back.

Lift the hold only once HashiCorp confirms it has rotated its signing keys:

```sh
arkwarden-import aws --lift-hashicorp-hold ...
# or: ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true
```

Roots generated while the hold was on keep their `<= ...` bound: remove it yourself, or generate them again with `--regenerate`.

The hold is set by the command line, the environment, or, for `arkwarden-import mcp`, the server's own start-up flags and environment. A tool call of the MCP server can't change it: the server refuses arguments that set `--lift-hashicorp-hold` or `--min-release-age`, and a configuration file can't set either (they are flags of the command line alone).

## The minimum release age

A provider release of any publisher is chosen for a new root only once it is seven days old, by the date the Terraform Registry gives it, so that a hostile release is found and pulled before it is used. Set another age, or none, with a flag or the environment:

```sh
arkwarden-import aws --min-release-age=72h ...   # or ARKWARDEN_IMPORT_MIN_RELEASE_AGE=72h
arkwarden-import aws --min-release-age=0 ...     # no minimum
```

The age gate fails open: where the registry's dates can't be read, or it publishes none (the OpenTofu registry), the age isn't checked for a provider of another publisher, and the log says so. For `hashicorp/*` providers the hold fails closed instead (see above), so the dates matter there. The age applies to the release chosen for a new root: a root generated before keeps the release its lock file pins (see [Usage](usage.md)).

## Commit the lock file

Each generated root has a `.terraform.lock.hcl` with the provider's checksums for every platform. Commit it. With it, `terraform init` installs the release it pins, checked against those checksums, and not whichever release the registry offers that day. Don't run `terraform init -upgrade` with cloud credentials in the environment, and review a lock file change like a dependency update.
