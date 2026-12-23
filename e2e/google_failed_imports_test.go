// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || google)

package e2e

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// An import that can't run exits 2 and writes a report that says why, and
// so does one whose engine can't reach the registry from any root. None holds a credential.
func TestGoogleFailedImports(t *testing.T) {
	e := seedGoogle(t)
	pointAtAssetSearch(t, e)

	t.Run("no engine binary", func(t *testing.T) {
		out := t.TempDir()
		missing := filepath.Join(t.TempDir(), "no-such-terraform")
		res := runImporter(t, nil, googleArgs(e, missing, out, "--all")...)
		t.Logf("exit %d\n%s", res.exit, tail(res.stderr, 600))
		// docs/output.md: exit 2 is "the import couldn't run, for example
		// without a Terraform binary", with or without --allow-partial.
		if res.exit != 2 {
			t.Errorf("exit %d for a missing engine, want 2", res.exit)
		}
		if !strings.Contains(res.combined(), "--terraform-path") {
			t.Errorf("the message does not say how to name another engine:\n%s", tail(res.combined(), 600))
		}
		if rep := reportExit(t, out); rep != 2 {
			t.Errorf("report.json says exit_code %d, want 2", rep)
		}
		partial := runImporter(t, nil, googleArgs(e, missing, t.TempDir(), "--all", "--allow-partial")...)
		if partial.exit != 2 {
			t.Errorf("exit %d for a missing engine with --allow-partial, want 2", partial.exit)
		}
		if hits := treeHits(t, out, "e2e-placeholder"); len(hits) > 0 {
			t.Errorf("credential-looking values in %v", hits)
		}
	})
	t.Run("invalid selection file", func(t *testing.T) {
		out := filepath.Join(t.TempDir(), "out")
		sel := filepath.Join(t.TempDir(), "selection.yaml")
		if err := os.WriteFile(sel, []byte("version: 1\nresources: [unclosed\n  - : :\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		res := runImporter(t, nil, googleArgs(e, e.execPath, out, "--selection="+sel)...)
		t.Logf("exit %d\n%s", res.exit, tail(res.stderr, 600))
		if res.exit != 2 {
			t.Errorf("exit %d, want 2", res.exit)
		}
		if !strings.Contains(res.combined(), "selection.yaml") || !strings.Contains(res.combined(), "line 1") {
			t.Errorf("the message does not name the file and the line:\n%s", res.combined())
		}
		// docs/output.md: an import that can't run still writes its report.
		if rep := reportExit(t, out); rep != 2 {
			t.Errorf("report.json says exit_code %d, want 2", rep)
		}
	})
	t.Run("engine cannot reach the registry", func(t *testing.T) {
		out := t.TempDir()
		wrapper, _ := wrapEngine(t, e.execPath, "offline")
		res := runImporter(t, nil, googleArgs(e, wrapper, out, "--all")...)
		t.Logf("exit %d\n%s", res.exit, tail(res.stderr, 900))
		// docs/output.md: nothing was imported, so there is nothing partial to
		// accept: exit 2, with or without --allow-partial.
		if res.exit != 2 {
			t.Errorf("exit %d when init fails in every root, want 2", res.exit)
		}
		partial := runImporter(t, nil, googleArgs(e, wrapper, t.TempDir(), "--all", "--allow-partial")...)
		if partial.exit != 2 {
			t.Errorf("exit %d when init fails in every root with --allow-partial, want 2", partial.exit)
		}
		if !strings.Contains(res.combined(), "no such host") && !strings.Contains(res.combined(), "could not connect") {
			t.Errorf("the engine's cause is not in the output:\n%s", tail(res.combined(), 900))
		}
		if !strings.Contains(res.combined(), "--terraform-path") {
			t.Errorf("the message does not say what to check:\n%s", tail(res.combined(), 900))
		}
		if rep := reportExit(t, out); rep != res.exit {
			t.Errorf("report.json says exit_code %d, the process exited %d", rep, res.exit)
		}
	})
}

// reportExit is the exit_code the report in out says.
func reportExit(t *testing.T, out string) int {
	t.Helper()
	var rep struct {
		ExitCode int `json:"exit_code"`
	}
	if err := json.Unmarshal([]byte(readFile(t, filepath.Join(out, "_reports", "report.json"))), &rep); err != nil {
		t.Fatal(err)
	}
	return rep.ExitCode
}
