// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// A root that already has a .terraform directory, which may hold someone
// else's provider binaries, gets a TF_DATA_DIR of the run's own; one that
// has none keeps its working files in its own, on every later run too.
func TestImportNeverUsesARootsOwnTerraformDir(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake terraform is a shell script")
	}
	seen := filepath.Join(t.TempDir(), "seen")
	bin := filepath.Join(t.TempDir(), "terraform")
	script := "#!/bin/sh\ncase \"$1\" in version) echo '{\"terraform_version\":\"1.16.1\"}';; init) echo \"$TF_DATA_DIR\" >> " + seen + ";; esac\n"
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	planted, fresh := t.TempDir(), t.TempDir()
	if err := os.MkdirAll(filepath.Join(planted, ".terraform", "providers"), 0o755); err != nil {
		t.Fatal(err)
	}
	s := &shared{}
	defer s.removeIsolation()
	tr := terraformRun{execPath: bin, pluginCacheDir: t.TempDir(), dataDirs: &s.dataDirs}
	dataDir := func(dir string) string {
		t.Helper()
		if err := os.Remove(seen); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		tf, err := tr.in(dir)
		if err != nil {
			t.Fatal(err)
		}
		if err := tf.Init(context.Background()); err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(seen)
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(content))
	}

	if got := dataDir(planted); got == "" || strings.HasPrefix(got, planted) {
		t.Errorf("TF_DATA_DIR is %q for a root with a .terraform, want one of the run's own", got)
	}
	if got := dataDir(fresh); got != "" {
		t.Errorf("TF_DATA_DIR is %q for a fresh root, want none", got)
	}
	// What the run's own init leaves there is used again.
	if err := os.MkdirAll(filepath.Join(fresh, ".terraform"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := dataDir(fresh); got != "" {
		t.Errorf("TF_DATA_DIR is %q for a root the run initialised, want none", got)
	}
}
