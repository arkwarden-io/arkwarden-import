// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package version holds the version arkwarden-import reports, which release
// builds set at link time.
package version

import "runtime/debug"

// Version is arkwarden-import's version, as the CLI, the MCP server, reports and
// resume fingerprints give it.
//
// Release builds set it with
//
//	-ldflags "-X github.com/arkwarden-io/arkwarden-import/internal/version.Version=v1.2.3"
//
// which only works on a package-level string variable whose initial value
// is a constant, so it must stay one. A build that sets none takes the main
// module's version from the build information, see buildVersion.
var Version = devVersion

// devVersion is the version of a build that sets none and records none. It
// also tells buildVersion that the linker left Version alone.
const devVersion = "v0.2.0-dev"

// init adopts the version the Go build information records, as go install
// module@version and builds in a git checkout record one. The linker's
// value is already in Version by now, and wins.
func init() {
	if info, ok := debug.ReadBuildInfo(); ok {
		Version = buildVersion(Version, info.Main.Version)
	}
}

// buildVersion returns the version a build reports: recorded, the main
// module's version from the build information, when set is still devVersion
// and recorded is a real version (neither empty nor "(devel)", which go
// test and builds without version control information record), and set
// otherwise. Neither string is checked or changed.
func buildVersion(set, recorded string) string {
	if set == devVersion && recorded != "" && recorded != "(devel)" {
		return recorded
	}
	return set
}

// Contract is the version of the command-line contract: the commands, flags,
// exit codes and JSON outputs that programs driving arkwarden-import, such as
// its Python and npm packages, rely on (see docs/reference/stability.md).
// arkwarden-import version --format json reports it. It is 1 until a change
// that breaks such a program, which raises it by one; a change that only
// adds, such as a new flag or a new key, keeps it.
const Contract = 1

// unknownCommit is what Commit returns for a build that records no commit.
const unknownCommit = "unknown"

// Commit returns the commit this build was made from, as the Go build
// information records it for a build in a git checkout, such as a release
// build or make build; "unknown" for any other, such as go install
// module@version or go test.
func Commit() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		return commitOf(info.Settings)
	}
	return unknownCommit
}

// commitOf returns the revision the build settings record, or unknownCommit.
func commitOf(settings []debug.BuildSetting) string {
	for _, s := range settings {
		if s.Key == "vcs.revision" && s.Value != "" {
			return s.Value
		}
	}
	return unknownCommit
}
