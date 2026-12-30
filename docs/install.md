# Install

ArkWarden Import runs Terraform or OpenTofu to generate configuration. It finds an engine in this order:

| Engine flag | Used if on `PATH` | Otherwise downloaded |
|---|---|---|
| `--engine=terraform` (default) | Terraform 1.5 or later | the newest 1.17 release, checked against HashiCorp's signed checksums |
| `--engine=tofu` | OpenTofu 1.6 or later | the newest 1.13 release, checked against the OpenTofu project's signed checksums |

`--terraform-path` names a binary to use instead. A Terraform you install yourself may be newer than 1.17. 1.17 and 1.13 are the releases ArkWarden Import is tested with, and the container image's. Terraform downloads the providers itself, so there is nothing else to install. [Terraform or OpenTofu](terraform-or-opentofu.md) says what differs between the two.

## From a release

A release has one build for each cloud: `aws`, `azure` and `google`. Each has only its own cloud's SDK, so it is a third to a quarter of the size of a build with all three, and its `arkwarden-import` command is the same in all of them. The other clouds' commands are missing: in an `aws` build, `arkwarden-import azure` fails with `unknown command "azure"`, and `discover azure --services=resource_graph` fails with `unknown flag: --services`. `arkwarden-import --help` lists the clouds your build has. Pick the cloud you import. Each [release](https://github.com/arkwarden-io/arkwarden-import/releases) has archives for each, for Linux, macOS and Windows on amd64 and arm64. It also has one checksum file, signed with [cosign](https://github.com/sigstore/cosign) from the release workflow (keyless, no long-lived key), SBOMs and build provenance. To verify a download, check the checksum file's signature, then the archive's checksum:

```sh
VERSION=0.1.4
ARCHIVE="arkwarden-import_${VERSION}_aws_linux_amd64.tar.gz"
SUMS="arkwarden-import_${VERSION}_SHA256SUMS"
# The commit the release's tag names. The release workflow runs from main, so
# its certificate names main, and this commit too: a checksum file that
# another run of the workflow signed doesn't verify for this release.
COMMIT=$(gh api -H "Accept: application/vnd.github.sha" "repos/arkwarden-io/arkwarden-import/commits/v${VERSION}")
cosign verify-blob \
  --certificate-identity "https://github.com/arkwarden-io/arkwarden-import/.github/workflows/release.yml@refs/heads/main" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-github-workflow-sha "$COMMIT" \
  --bundle "${SUMS}.sigstore.json" "$SUMS"
# Only the archive's own line, so that a name that isn't in the file fails,
# where --ignore-missing would check nothing and pass. On macOS, use
# shasum -a 256 in place of sha256sum.
grep -F " ${ARCHIVE}" "$SUMS" | sha256sum --check -
```

`gh` is the [GitHub CLI](https://cli.github.com/). The last command must print `<archive>: OK`; with no output, or an error, the archive's name isn't in the checksum file, and the archive isn't verified. `install.sh` and the GitHub Action make the same checks.

The archives' build provenance is attested on GitHub; with the [GitHub CLI](https://cli.github.com/), `gh attestation verify "arkwarden-import_${VERSION}_aws_linux_amd64.tar.gz" --repo arkwarden-io/arkwarden-import` checks it. The images' build provenance is attested too, in the registry beside each image: `gh attestation verify "oci://ghcr.io/arkwarden-io/arkwarden-import:v${VERSION}-aws" --repo arkwarden-io/arkwarden-import` checks it.

Each archive is named after the release, the cloud, the system and the architecture, such as `arkwarden-import_0.1.3_aws_linux_amd64.tar.gz` or `arkwarden-import_0.1.3_azure_windows_amd64.zip`, and holds the `arkwarden-import` binary (`arkwarden-import.exe` on Windows) with the licence and the README. Extract it into a directory on your `PATH`. On Windows, which the install script doesn't cover, the zip, the container image and Go are the ways to install. [PowerShell equivalents](windows.md) shows how to unzip it and put it on `PATH`.

## Container image

One image for each cloud, `ghcr.io/arkwarden-io/arkwarden-import:<version>-<cloud>`, such as `v0.1.4-aws`, `v0.1.4-azure` or `v0.1.4-google` (linux/amd64 and linux/arm64, signed with cosign). Each includes pinned Terraform and OpenTofu binaries, and git for registry modules. The entry point is `arkwarden-import`, so the command starts with the provider (`aws`, `azure` or `google`):

```sh
docker run --rm --user "$(id -u):$(id -g)" \
  -e HOME=/tmp/home -e XDG_CACHE_HOME=/tmp/cache \
  -v "$PWD:/work" -v "$HOME/.aws:/tmp/home/.aws:ro" -e AWS_PROFILE \
  ghcr.io/arkwarden-io/arkwarden-import:latest-aws aws --all --services=vpc --regions=eu-west-2
```

### The container user

The image runs as a non-root user, uid 65532, in `/work`, with `HOME=/home/git`. So the command above runs it as your own user, with a writable `HOME` and cache, and mounts the credentials under that `HOME`. Without that, a Linux bind mount fails:

- `/work` is your directory, owned by you, so uid 65532 cannot write to it. The run stops at once with `mkdir infrastructure: permission denied`.
- The files in `~/.aws` are usually mode 600 and owned by you, so uid 65532 cannot read them.

What was checked, and what was not: the `permission denied` above, and the fix, were run on an image built from the same base, user, `HOME` and entry point as this one, with a Linux bind mount owned by uid 1000. The credentials file was read from `/tmp/home/.aws` that way. The published image itself was not run, so the Terraform and OpenTofu steps inside it are untested with `--user`. The cache is in `/tmp`, so each run downloads the providers again; mount a host directory on `/tmp/cache` to keep them.

The release workflow signs each image the same way as the checksum file. To verify an image before running it:

```sh
# The commit the release's tag names, so that another release's image doesn't
# verify under this tag.
COMMIT=$(gh api -H "Accept: application/vnd.github.sha" "repos/arkwarden-io/arkwarden-import/commits/v0.1.4")
cosign verify ghcr.io/arkwarden-io/arkwarden-import:v0.1.4-aws \
  --certificate-identity "https://github.com/arkwarden-io/arkwarden-import/.github/workflows/release.yml@refs/heads/main" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com \
  --certificate-github-workflow-sha "$COMMIT"
```

The tags are `v<version>-<cloud>`; `latest-<cloud>` is the newest release that isn't a prerelease. There is no tag without a cloud.

## With the install script

For Linux and macOS, including AWS CloudShell, Azure Cloud Shell and Google Cloud Shell. It downloads a release, checks the release's signature with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/), checks the archive against the signed checksum file, and installs the binary in `~/.local/bin`:

```sh
curl -fsSL https://raw.githubusercontent.com/arkwarden-io/arkwarden-import/main/install.sh | ARKWARDEN_IMPORT_CLOUD=aws sh
```

`ARKWARDEN_IMPORT_CLOUD` is `aws`, `azure` or `google`, and the script stops without it. It installs the latest release: GitHub never counts a prerelease as the latest. Two more variables change that:

- `ARKWARDEN_IMPORT_VERSION` names a release, prereleases included: `curl -fsSL https://raw.githubusercontent.com/arkwarden-io/arkwarden-import/main/install.sh | ARKWARDEN_IMPORT_CLOUD=aws ARKWARDEN_IMPORT_VERSION=v0.1.4 sh`.
- `ARKWARDEN_IMPORT_INSTALL_DIR` changes where the binary goes.

When it finishes, the script prints `Installed ...`. If `~/.local/bin` is not on your `PATH`, it also says to add it, for example with `export PATH="$HOME/.local/bin:$PATH"` in your shell's startup file.

### In a cloud shell

AWS CloudShell, Azure Cloud Shell and Google Cloud Shell don't include cosign, so the script stops before installing anything. Install cosign from its releases into your home directory first (AWS CloudShell and Google Cloud Shell keep it between sessions; Azure Cloud Shell does when it has a storage account):

```sh
mkdir -p ~/.local/bin
case "$(uname -m)" in
  x86_64) arch=amd64 sum=51c91de4d1a42872db0067b48518175e8cb08f6c1d53c21bdc8cb1c552f53afe ;;
  aarch64) arch=arm64 sum=c84ae4e7cf6e53144927a255cc74f160d737d916332d2e78eec681ec33b90977 ;;
esac
curl -fsSLo ~/.local/bin/cosign "https://github.com/sigstore/cosign/releases/download/v3.1.7/cosign-linux-$arch"
echo "$sum  $HOME/.local/bin/cosign" | sha256sum --check
chmod +x ~/.local/bin/cosign
export PATH="$HOME/.local/bin:$PATH"
curl -fsSL https://raw.githubusercontent.com/arkwarden-io/arkwarden-import/main/install.sh | ARKWARDEN_IMPORT_CLOUD=aws sh
```

`ARKWARDEN_IMPORT_SKIP_SIGNATURE=1` installs without cosign, checking only the archive's checksum:

```sh
curl -fsSL https://raw.githubusercontent.com/arkwarden-io/arkwarden-import/main/install.sh | ARKWARDEN_IMPORT_CLOUD=aws ARKWARDEN_IMPORT_SKIP_SIGNATURE=1 sh
```

> **Warning:** without the signature, nothing shows that the release workflow built the archive: the checksum file comes from the same place as the archive, so whoever could replace one could replace the other. Use it only where you accept that, and prefer installing cosign.

## With pip or npm

The same release binaries are published as Python and Node packages, one for each cloud, from version 0.1.2. The binary in a package is the one in the release archive, byte for byte; the packages' release workflow checks the checksum file's cosign signature and each archive's build provenance before it builds them. Use them where pip or npm is how you install tools, or to drive the binary from code with a typed client:

```sh
pipx run "arkwarden-import[aws]" version        # or pip install "arkwarden-import[aws]"
npx @arkwarden/import-aws version               # or npm install @arkwarden/import @arkwarden/import-aws
```

`azure` and `google` replace `aws` in the same way. The Python client is `arkwarden-import`, with the binary as an extra (`[aws]`, `[azure]` or `[google]`); the npm client is `@arkwarden/import`, and `@arkwarden/import-<cloud>` is the binary. The packages are built in [arkwarden-import-python](https://github.com/arkwarden-io/arkwarden-import-python) and [arkwarden-import-typescript](https://github.com/arkwarden-io/arkwarden-import-typescript).

## With Go

`go install -tags minimal,aws github.com/arkwarden-io/arkwarden-import@latest`, or `@v0.1.4` for a given release; `aws` is the cloud (`azure` or `google`), as in a release's build. Without the tags it builds every cloud, which takes several GB of memory.

## From source

With the Go release `go.mod` names (Go fetches it if yours is older and `GOTOOLCHAIN` allows):

```sh
git clone https://github.com/arkwarden-io/arkwarden-import.git
cd arkwarden-import
go build -o arkwarden-import .
```

A plain build has every provider. The module brings in three clouds' SDKs, so compiling all of it takes several GB of memory, and the binary is about 225 MB; a release has no such build. To build one cloud as a release does, `make build CLOUD=aws` (or `azure`, `google`), or list the providers you use after the `minimal` tag:

```sh
go build -tags minimal,aws -o arkwarden-import .          # AWS only
go build -tags minimal,aws,google -o arkwarden-import .   # AWS and Google Cloud
```

`make build-all` is the build with every cloud, for development.

The other providers' commands are then missing, and so is the way to read their clouds' state: `--managed-state` names the build tag a source needs, such as `-tags minimal,aws` for `s3://`. A configuration file's section of theirs, under `providers` or in an environment, is an error that names the build tag too, rather than going unread. HCP Terraform's state (`tfc://`) is read in every build. `drift` refuses roots whose backends are the other clouds', and reads `cloud` and `remote` in every build.

## In GitHub Actions

The [GitHub Action](https://github.com/arkwarden-io/arkwarden-import/blob/main/action/README.md) installs a release, checks its signature and checksum, and runs an import: `uses: arkwarden-io/arkwarden-import@<commit SHA>` with `version: v0.1.4`.

## Check the install

`arkwarden-import version` prints the version. `arkwarden-import version --format json` also lists the clouds in the build (`cloud`). `arkwarden-import services aws` (or `azure`, `google`) prints the services an import can name.
