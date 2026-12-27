# Stability

What a program that drives ArkWarden Import, such as a script, a CI job or a wrapper library, may rely on, and what keeps each promise true. Everything else, such as the wording of logs and of the text output, the order of lines in it and the files under `.arkwarden-import/`, may change in any release.

ArkWarden Import is at version 0.x: the promises below hold within a minor release, and a change that breaks one raises the minor version and is called out in the release notes. From 0.1.0 the exit codes below are fixed.

| Surface | Promise | Enforced by |
|---|---|---|
| [Commands and flags](#commands-and-flags) | Names, types and defaults are stable within a minor release | `internal/cli/testdata/cli_contract.golden.json`, tested |
| [Exit codes](#exit-codes) | 0, 1, 2, 3, 4, 5, 6, 130 and 143 mean what the table says | this page, [Output](../output.md#exit-codes) and the code's tests |
| [Stopping a run](#stopping-a-run) | `--stop-on-stdin-close` and `ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE` stop a run as Ctrl-C does, when standard input closes | the code's tests |
| [stdout and stderr](#stdout-and-stderr) | stdout carries a command's output and nothing else; logs go to stderr | a test of the source |
| [JSON documents](#json-documents) | Versioned, with a JSON Schema for each, which only gains keys within a version | the schemas and their tests |
| [The version contract](#the-version-contract) | `arkwarden-import version --format json` says which contract the binary speaks | tested |

## Experimental features and unstable formats

The promises above don't cover what is experimental. It may change or be removed in any release, without raising the minor version or `contract`:

- a feature or flag the docs or its help call experimental, such as [policy preview](../usage.md#policy-before-import) (`--policy-preview`) and `--imports-in-modules`;
- the documents `arkwarden-import export` writes: their formats are not stable yet.

## Commands and flags

The commands, their flags (name, shorthand, type, default, whether it is required, whether it is persistent) and the number of arguments each takes are in the [command-line reference](cli.md). A golden file, `internal/cli/testdata/cli_contract.golden.json`, records all of it, and a test fails when a command or flag changes without it. A release publishes the file as `contract.json`, so that a wrapper can generate its options from the contract of the binary it runs.

Within a minor release, a flag is neither removed, renamed nor given another type or default, and no flag becomes required. A new command or flag is no change to the contract. A release that changes any of them raises the minor version.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | The command did what it was asked, and nothing it found is left over |
| 1 | The command ran, and its result is incomplete (see below) |
| 2 | The command could not run: no credentials, no Terraform binary, a flag or argument it rejects, a root it couldn't check, or any other error before or while it ran |
| 3 | `import` with `--allow-partial`: something couldn't be imported, and the output has the rest |
| 4 | `drift --detailed-exitcode` only: drift is left, a change the next apply reverts or that can't be assessed |
| 5 | `drift --detailed-exitcode` only: a change it was told to accept failed verification, so its edit wasn't written (`rejected_by_plan` or `rejected_by_check` in `drift.json`) |
| 6 | `import` with `--policy-fail-on` or `--policy-fail-on-unjudged` only: a selected resource has a finding of the `--policy` rules at or above the level, or its tags weren't read, so nothing was read from the cloud or generated (`policy.stopped` in `report.json`) |
| 130 | Interrupted (Ctrl-C, SIGINT) |
| 130 | Interrupted (Ctrl-C, SIGINT), or standard input closed with `--stop-on-stdin-close` (see [Stopping a run](#stopping-a-run)) |
| 143 | Terminated (SIGTERM) |

Codes 1, 3, 4, 5 and 6 are results, not failures to run: the command wrote its output, and the report, `drift.json` or the verify results say what was found. Only 2 means the output may be missing or an earlier run's.

Code 1 has these meanings, by command, and drift never exits with it:

- `import` (and `cfn convert`): something couldn't be imported or converted, and `--allow-partial` isn't set.
- `verify`: a check of the verification gate failed.

[Output](../output.md#exit-codes) and [Drift](../drift.md#exit-codes) have each command's table in full.

## Stopping a run

A wrapper library on Windows can't send Ctrl-C to a child process. It can ask for the same stop by closing the child's standard input, if it starts the child with `--stop-on-stdin-close` or with `ARKWARDEN_IMPORT_STOP_ON_STDIN_CLOSE=true` in its environment:

- **Where it applies.** The commands that run long and catch Ctrl-C: the provider commands (`arkwarden-import aws`, `azure`, `google`, and `discover`), `verify`, `drift` and `policy`. The other commands finish before a wrapper would stop them.
- **What happens.** When standard input reaches its end, or reading it fails, the command behaves as on the first Ctrl-C (SIGINT): Terraform is interrupted, the report is written, and the exit code is 130. Whatever is written to standard input before that is discarded. A second Ctrl-C or SIGTERM after that stops the process at once, as a second Ctrl-C does.
- **No prompts.** While the option is on, nothing reads standard input for a prompt: the picker doesn't open (`discover` leaves the selection file to be edited), a role that needs an MFA code fails with an error, and `cfn convert -` refuses to read a template from standard input.
- **Not for `mcp`.** `arkwarden-import mcp` serves the protocol on standard input, so it refuses the option, by the flag or by the variable, with an error and exit code 2.
- **Older binaries.** A binary without the option ignores the variable, so a wrapper can set it for any version; set the flag only for a version whose [contract](cli.md) lists it. A wrapper must keep standard input open, with a pipe it holds, for as long as the run should go on: an input that is closed or empty from the start, such as `/dev/null`, stops the run at once.

The flag overrides the variable, and `false` turns it off. A [configuration file](../configuration.md) can't set it.

## stdout and stderr

stdout holds what a command outputs: its text output, or its JSON with `--format json`, and nothing else. The logs, at any level (`--verbose` makes them more detailed), and the progress lines go to stderr. A program can read stdout as data, and show or keep stderr. `arkwarden-import mcp` is the same: its protocol runs over stdout, and its logs go to stderr.

A test reads the source for anything that prints to stdout other than through a command's own writer.

## JSON documents

Each JSON document ArkWarden Import writes or prints has a version, in `schema_version` or in `schema` (for example `arkwarden-import/drift/v1`), and a JSON Schema (2020-12), published in the repository under [`schemas/`](https://github.com/arkwarden-io/arkwarden-import/tree/main/schemas) and as assets of each release.

| Document | Where | Schema |
|---|---|---|
| The import report | `_reports/report.json`, `import --format json`, `report --format json` | `report-v1.schema.json` |
| The selection file | the file `discover` writes, YAML read as JSON | `selection-v1.schema.json` |
| The verify results | `_reports/verify.json`, `verify --format json` | `verify-v1.schema.json` |
| The drift report | `_reports/drift.json`, `drift --format json` | `drift-v1.schema.json` |
| The estate ranking | `estate --format json` | `estate-v1.schema.json` |
| The drift decisions file | the decisions file (`drift.yaml` by default), YAML read as JSON | `drift-decisions-v1.schema.json` |
| The policy input | what an OPA policy in package `inventory` sees about one selection entry | `policy-input-v1.schema.json` |
| The exports | `arkwarden-import export --schema <name>` | `inventory`, `run`, `gate`, `graph`, `drift-summary`, `ocsf-inventory` and `ocsf-findings`, each `<name>-v1.schema.json` (see [Export](../export.md)) |
| The version | `version --format json` | the contract below |

The discover summary (`discover --format json`) has a `schema_version` and keys a golden test keeps, but no schema file yet. The verify results are an array, one entry for each root checked, so they have no `schema_version`: their version is the name of the schema file.

A version only gains: within it, keys are added and never removed, renamed or given another meaning or type, and what a key's value may be (an enum such as a failure code) only widens. A change that does one of those raises the version, and the schema file gets a new name, such as `report-v2.schema.json`. The schemas are closed (`additionalProperties: false`), so a document of a newer release of the same version may have a key an older schema rejects: a program that reads a document should ignore the keys it doesn't know, and validate against the schema of the release that wrote it, which is the one to check a document fully with.

`report.json` and the other documents leave out keys that are empty (`omitempty` in the schema's terms: such a key isn't required), but the arrays that are always there (a report's `types` and `directories`, a directory's `imported`, a root's `checks` in the verify results) are `[]` when they have nothing in them, never `null`.

## The version contract

```console
$ arkwarden-import version --format json
{
  "version": "v0.1.0",
  "cloud": ["aws"],
  "engine_support": {
    "terraform": {"minimum": "1.5.0", "tested": "1.17.0"},
    "opentofu": {"minimum": "1.6.0", "tested": "1.13.0"}
  },
  "contract": 1,
  "commit": "b384c875..."
}
```

| Key | Meaning |
|---|---|
| `version` | The release, as `arkwarden-import version` prints it |
| `cloud` | The clouds this binary has, by the name of their command (`aws`, `azure`, `google`): one for a release build |
| `engine_support` | The oldest release of Terraform and OpenTofu the generated configuration works with, and the newest release of each ArkWarden Import is tested with |
| `contract` | The version of the contract on this page: the commands and flags, the exit codes, the JSON documents. It is 1 until a change breaks a program that relies on them, which raises it by one. A change that only adds, such as a new flag or key, keeps it |
| `commit` | The commit the binary was built from, or `unknown` for a build that records none |

A program that drives ArkWarden Import checks `contract` first, and refuses a binary whose contract it doesn't know. `arkwarden-import version` without `--format` prints one line, `arkwarden-import <version>`, as before.
