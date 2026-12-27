# Emergency release

How a security fix ships from this repository without waiting for the normal release cadence. Response targets and
how to report a vulnerability are in [SECURITY.md](SECURITY.md).

1. **Keep it private.** Open a draft security advisory for the report in this repository (**Security → Advisories →
   New draft security advisory**), and request a CVE from it if one applies. Prepare the fix in the advisory's
   temporary private fork. Actions don't run there, so run the tests locally.
2. **Fix PR.** When the fix is ready, open it against `main` as a `fix:` commit (`fix!:` if it changes behaviour
   users rely on). Every required check runs, as on any pull request; none is skipped. Merge it as soon as
   they pass, to keep the window between the public fix and the release short.
3. **Dependency cooldowns don't hold a fix back.** The cooldowns in `.github/dependabot.yml` delay only
   Dependabot's version updates. Dependabot security updates ignore them, and the fix PR can bump any
   dependency by hand.
4. **An upstream fix less than 24 hours old.** Go modules have no install-time age gate here. Take the upstream
   fix as an exact version in `go.mod`, check its `go.sum` hashes come from the module proxy, and that `govulncheck ./...` is clean, and say in
   the fix PR that the version is newer than the usual cooldown.
5. **Release.** The release gate needs, on the commit to release, a full Tests run, a Release check of every
   target and each cloud's sandbox round trip of the main estate with both Terraform and OpenTofu (see [Releases](docs/development.md#releases)). Run
   them, then choose the next patch version and run
   `gh workflow run release.yml --ref main -f version=vX.Y.Z`. The run checks the version is new and that the
   commit passed the release gate, then waits for approval in the `release` environment before it tags. GoReleaser
   builds the archives and the image; cosign signs the checksums and the image, the archives' provenance is
   attested, and only then is the draft release made public. Don't use the `unchecked` input: it skips the
   release-gate check and is only for a broken gate.
   Then release the wrappers from the same tag: `arkwarden-import-typescript` (npm) and `arkwarden-import-python`
   (PyPI), each through its `release.yml` with `tag=vX.Y.Z` and `dry_run=false`.
6. **Check what shipped.**
   - `gh attestation verify <archive> --repo arkwarden-io/arkwarden-import` passes for the archives.
   - The signed checksums verify with cosign.
   - `released-action.yml` passes when run against the new tag.
7. **Publish the advisory.** Publish the draft advisory, naming the fixed version and its commit SHA. Published advisories reach
   the GitHub Advisory Database, which drives Dependabot alerts for everyone who depends on this module and its Action.
8. **Tell users who pin.** Workflows that pin the Action or a binary to a commit SHA or an exact version keep the old one: the advisory gives the new version and commit SHA. Go programs that import the module need `go get github.com/arkwarden-io/arkwarden-import@vX.Y.Z`.
