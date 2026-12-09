# Windows and PowerShell

The install script and the examples in these docs are for Linux and macOS shells. On Windows, use the zip from a release and PowerShell. This page gives the PowerShell version of the commands you need first. Inside WSL, the Linux install script and examples should apply; this is untested.

## Install

Download the zip of your cloud from the [releases page](https://github.com/arkwarden-io/arkwarden-import/releases), for example `arkwarden-import_0.1.0_aws_windows_amd64.zip`, then:

```powershell
$dir = "$env:LOCALAPPDATA\arkwarden-import\bin"
Expand-Archive .\arkwarden-import_0.1.0_aws_windows_amd64.zip -DestinationPath $dir
$user = [Environment]::GetEnvironmentVariable("Path", "User")
[Environment]::SetEnvironmentVariable("Path", "$user;$dir", "User")
$env:Path += ";$dir"
arkwarden-import version
```

The two `Path` lines add the directory to your user's `Path` for good, without copying the machine's entries into it. The `$env:Path` line makes it work in this window. To verify the signature first, see [Install](install.md#from-a-release).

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
