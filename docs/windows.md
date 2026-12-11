# Windows and PowerShell

The install script and the examples in these docs are for Linux and macOS shells. On Windows, use the zip from a release and PowerShell. This page gives the PowerShell version of the commands you need first. Inside WSL, the Linux install script and examples should apply; this is untested.

## Install

Verify the download first, then install it. This checks the checksum file's signature with [cosign](https://docs.sigstore.dev/cosign/system_config/installation/) (`winget install sigstore.cosign`), then the zip's checksum, as [Install](install.md#from-a-release) does. It downloads the zip of your cloud, here AWS, the checksum file and its signature from the [releases page](https://github.com/arkwarden-io/arkwarden-import/releases):

```powershell
$version = "0.1.0"
$zip = "arkwarden-import_${version}_aws_windows_amd64.zip"
$sums = "arkwarden-import_${version}_SHA256SUMS"
$base = "https://github.com/arkwarden-io/arkwarden-import/releases/download/v$version"
foreach ($file in $zip, $sums, "$sums.sigstore.json") {
  Invoke-WebRequest "$base/$file" -OutFile $file -ErrorAction Stop
}

# The commit the release's tag names. The release workflow runs from main, so
# its certificate names main, and this commit too: a checksum file that
# another run of the workflow signed doesn't verify for this release.
$commit = Invoke-RestMethod "https://api.github.com/repos/arkwarden-io/arkwarden-import/commits/v$version" `
  -Headers @{ Accept = "application/vnd.github.sha" } -ErrorAction Stop
cosign verify-blob `
  --certificate-identity "https://github.com/arkwarden-io/arkwarden-import/.github/workflows/release.yml@refs/heads/main" `
  --certificate-oidc-issuer https://token.actions.githubusercontent.com `
  --certificate-github-workflow-sha "$commit" `
  --bundle "$sums.sigstore.json" $sums
if ($LASTEXITCODE -ne 0) { throw "the checksum file's signature doesn't verify: not installing" }

# The zip's own line, so that a name the file doesn't list fails.
$line = Get-Content $sums | Where-Object { $_ -match "^[0-9a-fA-F]{64}\s+\*?$([regex]::Escape($zip))$" }
if (-not $line) { throw "${zip} isn't in ${sums}: not installing" }
$expected = ($line -split "\s+")[0]
if ((Get-FileHash -Algorithm SHA256 $zip).Hash -ne $expected) { throw "${zip} doesn't match its checksum: not installing" }

$dir = "$env:LOCALAPPDATA\arkwarden-import\bin"
Expand-Archive $zip -DestinationPath $dir
$user = [Environment]::GetEnvironmentVariable("Path", "User")
[Environment]::SetEnvironmentVariable("Path", "$user;$dir", "User")
$env:Path += ";$dir"
arkwarden-import version
```

Nothing is unzipped unless both checks pass. The last four lines add the directory to your user's `Path` for good, without copying the machine's entries into it; the `$env:Path` line makes it work in this window. For another cloud, change `aws` in `$zip`; for an Arm machine, `amd64` to `arm64`.

## Equivalents

| Linux and macOS | PowerShell |
|---|---|
| `export AWS_PROFILE=prod` | `$env:AWS_PROFILE = "prod"` |
| `export ARM_SUBSCRIPTION_ID=<id>` | `$env:ARM_SUBSCRIPTION_ID = "<id>"` |
| `export TF_VAR_db_password=...` | `$env:TF_VAR_db_password = "..."` |
| `rm imports.tf` | `Remove-Item imports.tf` |
| `cd infrastructure/aws/123456789012/eu-west-2` | `cd infrastructure\aws\123456789012\eu-west-2` (forward slashes work too) |
| a command over several lines, ending in `\` | end each line but the last with a backtick: `` ` `` |
| `--services='*'` | `--services='*'` (single quotes work the same) |
| `jq -r '.failures[]?' infrastructure/_reports/report.json` | `(Get-Content infrastructure\_reports\report.json -Raw \| ConvertFrom-Json).failures` |

In PowerShell a comma makes a list, so quote a value that has commas, such as `--services="vpc,subnet,sg,s3"`, to pass it as one argument. This is the AWS import from the [Quickstart](quickstart.md), not run on Windows:

```powershell
$env:AWS_PROFILE = "prod"
aws sts get-caller-identity
arkwarden-import discover aws --services="vpc,subnet,sg,s3" --regions=eu-west-2
arkwarden-import aws --services="vpc,subnet,sg,s3" --regions=eu-west-2 `
  --selection=selection.yaml
```

## Where things are

- The provider cache is `%LOCALAPPDATA%\arkwarden-import\plugins` (see [Disk space for providers](troubleshooting.md#disk-space-for-providers)).

## Not tested

- Long paths. A root's path plus the provider directories can be long. If Terraform reports that it cannot create a file, enable Windows long paths, or use a short `--out`. This is a general Windows limit, not tested with ArkWarden Import.
