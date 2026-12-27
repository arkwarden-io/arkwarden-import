// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
)

// --resume refuses a merged root's environment whose resources or options
// have changed, rather than generating it over earlier hand edits.
func TestDecideRootResumeKeepsAMergedRoot(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	dir := filepath.Join(out, "dev", "app")
	writeRootFiles(t, dir, map[string]string{rootfile.VersionsFileName: "terraform {}\n", "sqs.tf": "# mine\n"})
	if err := saveCheckpoint(out, dir, "fp", &engine.Result{}); err != nil {
		t.Fatal(err)
	}
	if err := setAside(out, dir); err != nil {
		t.Fatal(err)
	}
	c := &listedCall{options: Options{Out: out, Resume: true}}
	d, err := c.decideRoot(dir, "changed")
	if err != nil {
		t.Fatal(err)
	}
	if d.mode != rootRefused || !strings.Contains(d.reason.Error(), dir) || !strings.Contains(d.reason.Error(), "--regenerate") {
		t.Errorf("mode %d, reason %v, want a refusal", d.mode, d.reason)
	}
}
