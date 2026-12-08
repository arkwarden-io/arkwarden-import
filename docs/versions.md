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
| Any other `hashicorp/*` provider | The newest release the registry dates before 5 December |

A Terraform you installed yourself is used as it is. OpenTofu and providers of other publishers aren't held.

The generated roots keep the hold after the run: `required_providers` stops at the last release, such as `version = "~> 8.12, <= 8.12.0"`, so a later `terraform init` by you or your CI can't install a newer release either. The `bootstrap` root's provider ranges stop there too. When a newer release was skipped, the log says which and why (`hashicorp/aws 6.76.0: skipped, newer than 6.75.0, the last release before the 5 December 2026 HashiCorp CI breach`), and the report says the provider is held back.

Lift the hold only once HashiCorp confirms it has rotated its signing keys:

```sh
arkwarden-import aws --lift-hashicorp-hold ...
# or: ARKWARDEN_IMPORT_LIFT_HASHICORP_HOLD=true
```

Roots generated while the hold was on keep their `<= ...` bound: remove it yourself, or generate them again with `--regenerate`.

## The minimum release age

A provider release of any publisher is chosen for a new root only once it is seven days old, by the date the Terraform Registry gives it, so that a hostile release is found and pulled before it is used. Set another age, or none, with a flag or the environment:

```sh
arkwarden-import aws --min-release-age=72h ...   # or ARKWARDEN_IMPORT_MIN_RELEASE_AGE=72h
arkwarden-import aws --min-release-age=0 ...     # no minimum
```

The OpenTofu registry publishes no dates, so the age can't be checked there, and the log says so; the hold's last releases still apply. The age applies to the release chosen for a new root: a root generated before keeps the release its lock file pins (see [Usage](usage.md)).

## Commit the lock file

Each generated root has a `.terraform.lock.hcl` with the provider's checksums for every platform. Commit it. With it, `terraform init` installs the release it pins, checked against those checksums, and not whichever release the registry offers that day. Don't run `terraform init -upgrade` with cloud credentials in the environment, and review a lock file change like a dependency update.
