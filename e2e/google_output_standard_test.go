// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || google)

package e2e

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/providers/google"
)

// googleArgs are the arguments of a real import of the Google estate into
// out, with the engine in execPath.
func googleArgs(e googleEstate, execPath, out string, more ...string) []string {
	return append(append([]string{
		"import", "google",
		"--engine=" + e.engineName,
		"--terraform-path=" + execPath,
		"--out=" + out,
	}, googleScope()...), more...)
}

// pointAtAssetSearch points the program at the stand-in for Cloud Asset
// Inventory (see assetSearch) that the test's environment names.
func pointAtAssetSearch(t *testing.T, e googleEstate) {
	t.Helper()
	search := assetSearch(t, e.endpoint, e.state)
	t.Setenv(google.EndpointEnv, search.URL)
}

// TestGoogleOutputStandard checks what a fresh import of Google writes into
// versions.tf and the lock file, whether the README's commands work when
// they are run as written, and whether the code reads as hand-written.
func TestGoogleOutputStandard(t *testing.T) {
	e := seedGoogle(t)
	pointAtAssetSearch(t, e)
	out := t.TempDir()
	res := runImporter(t, nil, googleArgs(e, e.execPath, out, "--all", "--allow-partial")...)
	if res.exit != 0 && res.exit != 3 {
		t.Fatalf("exit %d:\n%s", res.exit, res.combined())
	}
	dirs := generatedDirs(t, out)

	for _, dir := range dirs {
		versions := readFile(t, filepath.Join(dir, "versions.tf"))
		// required_version within one major, providers ~>, the hold's
		// upper bound present.
		m := versionsRequired.FindStringSubmatch(versions)
		if m == nil || !strings.Contains(m[1], "< 2.0") {
			t.Errorf("%s: required_version %v is not bounded to one major:\n%s", dir, m, versions)
		}
		if !regexp.MustCompile(`version\s*=\s*"~> 8\.12, <= 8\.12\.0"`).MatchString(versions) {
			t.Errorf("%s: google is not ~> 8.12 with the hold's bound <= 8.12.0:\n%s", dir, versions)
		}
		lock := readFile(t, filepath.Join(dir, ".terraform.lock.hcl"))
		zh, h1 := strings.Count(lock, `"zh:`), strings.Count(lock, `"h1:`)
		// The registry's checksums of every platform's package are the zh: ones;
		// h1: ones are the local platform's only, until another platform runs init.
		if zh < 6 || h1 < 1 {
			t.Errorf("%s: lock file has %d zh: and %d h1: hashes", dir, zh, h1)
		}
		if !strings.Contains(lock, `version     = "8.12.0"`) {
			t.Errorf("%s: lock file does not pin 8.12.0:\n%s", dir, lock[:min(len(lock), 400)])
		}
		// (text-checkable part).
		for _, p := range handWrittenProblems(t, dir) {
			t.Errorf("%s", p)
		}
		if diff := engineFmtCheck(t, e.execPath, dir); diff != "" {
			t.Errorf("%s is not formatted:\n%s", dir, diff)
		}
	}

	// the README's commands, as written, in a fresh checkout.
	followNextSteps(t, out, dirs[0], e.execPath, e.plugins)
}
