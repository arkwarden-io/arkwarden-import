// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/filelock"
)

// The copy verify checks leaves out checkov's configuration files, at any
// depth, which would let a root set the options checkov scans it with,
// and keeps the root's other files.
func TestVerifyCopyLeavesOutCheckovConfig(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "root")
	files := []string{"main.tf", ".checkov.yaml", ".checkov.yml", "vars/.checkov.yaml", "vars/prod.tfvars"}
	for _, name := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x = 1\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	copied, remove, err := VerifyCopy(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	for _, name := range files {
		_, err := os.Stat(filepath.Join(copied, filepath.FromSlash(name)))
		if want := !checkovConfig(filepath.Base(name)); (err == nil) != want {
			t.Errorf("%s copied: %t, want %t", name, err == nil, want)
		}
	}
}

// leftCopy makes a copy of the root named root in parent, as a verify run
// that was killed leaves it: the marker VerifyCopy writes, with the holder
// it recorded, unlocked, and what the run had put in it.
func leftCopy(t *testing.T, parent, root, suffix, host string) string {
	t.Helper()
	dir := filepath.Join(parent, "."+root+verifyCopyInfix+suffix)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	holder := `{"pid":1,"host":"` + host + `","started":"2026-12-22T10:00:00Z"}` + "\n"
	for name, content := range map[string]string{verifyMarker: holder, "main.tf": "x = 1\n", "zz_arkwarden_hold_override.tf": "terraform {}\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// The next verify of a root removes the copy a killed run of it left,
// with the hold's override in it, and the copy of a run that is still
// going stays.
func TestVerifyCopyRemovesWhatAKilledRunLeft(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	dir := filepath.Join(parent, "root")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("x = 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	left := leftCopy(t, parent, "root", "111", host)

	running, removeRunning, err := VerifyCopy(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer removeRunning()
	if exists(left) {
		t.Errorf("the copy a killed run left is still there: %s", left)
	}
	// Another verify of the root, while the first is running.
	second, removeSecond, err := VerifyCopy(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer removeSecond()
	if !exists(filepath.Join(running, "main.tf")) {
		t.Errorf("the copy of a verify that is still running was removed: %s", running)
	}
	removeRunning()
	if exists(running) {
		t.Errorf("a finished verify left its copy: %s", running)
	}
	if !exists(second) {
		t.Errorf("finishing one verify removed another's copy")
	}
}

// Only a copy of the root's own, made by this program, is removed: not a
// directory of the same kind of name of another root, one without the
// marker, one another host holds, a file, or a link.
func TestVerifyCopyRemovesNothingElse(t *testing.T) {
	t.Parallel()
	parent := t.TempDir()
	dir := filepath.Join(parent, "root")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	host, err := os.Hostname()
	if err != nil {
		t.Fatal(err)
	}
	keep := []string{
		leftCopy(t, parent, "other", "111", host),
		leftCopy(t, parent, "root", "222", "another-host.example"),
		leftCopy(t, parent, "root", "abc", host),
	}
	// A directory the user made, with a name like a copy's but no marker.
	unmarked := filepath.Join(parent, ".root"+verifyCopyInfix+"333")
	if err := os.MkdirAll(unmarked, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(unmarked, "notes.txt"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// A file, and a link to a directory that holds a marker.
	file := filepath.Join(parent, ".root"+verifyCopyInfix+"444")
	if err := os.WriteFile(file, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	target := leftCopy(t, t.TempDir(), "root", "555", host)
	link := filepath.Join(parent, ".root"+verifyCopyInfix+"666")
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}
	keep = append(keep, unmarked, file, link, target)

	_, remove, err := VerifyCopy(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	for _, path := range keep {
		if !exists(path) {
			t.Errorf("%s was removed", path)
		}
	}
	if !exists(filepath.Join(target, "main.tf")) {
		t.Errorf("what the link leads to was emptied")
	}
}

// A copy that can't be removed whole, as one whose removal is cut short,
// keeps the marker that lets a later run remove it: the marker goes last.
func TestRemovingACopyKeepsItsMarkerUntilTheFilesAreGone(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 || runtime.GOOS == "windows" {
		t.Skip("needs a directory that refuses removal")
	}
	dir := filepath.Join(t.TempDir(), "root")
	writeTree(t, dir, map[string]string{"vars/prod.tfvars": "x = 1\n", "zz.auto.tfvars": "y = 2\n"})
	copied, remove, err := VerifyCopy(dir)
	if err != nil {
		t.Fatal(err)
	}
	stuck := filepath.Join(copied, "vars")
	if err := os.Chmod(stuck, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(stuck, 0o700)
		_ = os.RemoveAll(copied)
	})

	remove()

	if _, ok := filelock.ReadHolder(filepath.Join(copied, verifyMarker)); !ok {
		t.Errorf("the marker no longer says whose copy %s is", copied)
	}
	if exists(filepath.Join(copied, "zz.auto.tfvars")) {
		t.Errorf("a file that could be removed was left, after one that couldn't")
	}
}
