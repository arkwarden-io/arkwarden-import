// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package fsutil

import (
	"os"
	"path/filepath"
	"testing"
)

// A name a checkpoint records is lexically inside a directory, but a
// repository can commit a link in its place: removing the name must not
// follow a link out of the directory, and checking it must refuse one.
func TestNamedFilesDoNotLeaveTheDirectory(t *testing.T) {
	t.Parallel()
	base := t.TempDir()
	dir := filepath.Join(base, "stack")
	outside := filepath.Join(base, "outside")
	for path, body := range map[string]string{
		filepath.Join(outside, "canary.txt"): "keep",
		filepath.Join(dir, "main.tf"):        "x",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(dir, "vars")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	if err := os.Symlink(filepath.Join(outside, "canary.txt"), filepath.Join(dir, "link.tf")); err != nil {
		t.Fatal(err)
	}

	if err := RemoveIn(dir, "vars/canary.txt"); err == nil {
		t.Error("RemoveIn through a link to a directory: no error")
	}
	if _, err := os.Stat(filepath.Join(outside, "canary.txt")); err != nil {
		t.Fatalf("the file outside the directory is gone: %v", err)
	}
	for _, name := range []string{"vars/canary.txt", "vars", "link.tf"} {
		if err := CheckNames(dir, name); err == nil {
			t.Errorf("CheckNames(%q): no error for a link", name)
		}
	}
	if err := CheckNames(dir, "main.tf", "absent/file.tf"); err != nil {
		t.Errorf("CheckNames of plain names: %v", err)
	}

	// A link to a file is removed itself, not what it leads to.
	if err := RemoveIn(dir, "link.tf"); err != nil {
		t.Errorf("RemoveIn of a link to a file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(outside, "canary.txt")); err != nil {
		t.Errorf("removing a link removed what it leads to: %v", err)
	}
	if err := RemoveIn(dir, "main.tf"); err != nil {
		t.Errorf("RemoveIn: %v", err)
	}
	if err := RemoveIn(dir, "main.tf"); err != nil {
		t.Errorf("RemoveIn of a file that is gone: %v", err)
	}
	if err := RemoveIn(filepath.Join(base, "none"), "main.tf"); err != nil {
		t.Errorf("RemoveIn in a directory that is gone: %v", err)
	}
}
