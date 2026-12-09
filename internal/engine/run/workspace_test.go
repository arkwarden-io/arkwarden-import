// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package run

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// The hold's override file, which a run that was stopped can leave, is
// never part of a root's files.
func TestOpenWorkspaceSkipsTheHoldOverride(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"main.tf", tfrun.HoldOverrideFile} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("# "+name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ws, err := OpenWorkspace(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !ws.Has("main.tf") || ws.Has(tfrun.HoldOverrideFile) {
		t.Errorf("main.tf %v, override %v", ws.Has("main.tf"), ws.Has(tfrun.HoldOverrideFile))
	}
}
