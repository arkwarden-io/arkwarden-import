// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// A merge checkpoint can name, lexically inside the stack, a file under a
// directory the repository committed as a link out of it. Merging the
// stack again clears the files its checkpoint names, and must not remove
// the file the link leads to.
func TestClearPreviousDoesNotFollowALinkOutOfTheStack(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	stack := filepath.Join(out, "aws")
	outside := filepath.Join(t.TempDir(), "outside")
	canary := filepath.Join(outside, "canary.txt")
	for path, body := range map[string]string{canary: "keep", filepath.Join(stack, "main.tf"): "x"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(stack, "vars")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	s := &stackMerge{out: out, stack: stack, prev: &mergeCheckpoint{
		Merge: report.Merge{Merged: true},
		Files: []string{"main.tf", "vars/canary.txt"},
	}}
	if err := s.clearPrevious(); err == nil {
		t.Error("clearPrevious: no error for a file under a link out of the stack")
	}
	if _, err := os.Stat(canary); err != nil {
		t.Errorf("the file outside the stack is gone: %v", err)
	}
}

// The roots a checkpoint records to merge again are read from the output
// directory: one under a link is not one of the output's.
func TestRestoredMembersRefuseALinkedRoot(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(out, "dev")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	p := &mergePhase{out: out}
	prev := &mergeCheckpoint{Members: []mergeCheckpointMember{{Env: "dev", Path: "dev/eu-west-2", Scope: "aws/1/eu-west-2"}}}
	restored, why := p.restoredMembers(filepath.Join(out, "aws"), prev, []string{"dev"}, nil)
	if len(restored) != 0 || !strings.Contains(why, "symbolic link") {
		t.Errorf("restored %v, %q: want the root refused as a link", restored, why)
	}
}
