// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package repocheck

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The evidence is verified against the workflow that wrote it, on its
// branch and at its commit, not against every workflow of the repository.
func TestEvidenceVerificationIsPinned(t *testing.T) {
	for _, path := range []string{"action/README.md", "action/evidence.sh"} {
		content := readRepoFile(t, path)
		if strings.Contains(content, "--certificate-identity-regexp '^https://github.com/<owner>/<repo") && !strings.Contains(content, "Don't loosen") {
			t.Errorf("%s verifies evidence signed by any workflow of the repository", path)
		}
		for _, want := range []string{"--certificate-identity https://github.com/<owner>/<repo", "@refs/heads/", "--certificate-github-workflow-sha", "--certificate-github-workflow-repository", "--strict"} {
			if !strings.Contains(content, want) {
				t.Errorf("%s: the evidence check lacks %s", path, want)
			}
		}
	}
}

// Installing from a release checks the signature against the release's
// commit, and the archive's own checksum line: a name the checksum file
// doesn't list fails, where sha256sum --ignore-missing checks nothing and
// passes.
func TestInstallDocsVerifyTheArchive(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("needs bash")
	}
	docs := readRepoFile(t, "docs/install.md")
	for _, line := range strings.Split(docs, "\n") {
		if strings.Contains(line, "--ignore-missing") && !strings.HasPrefix(line, "#") {
			t.Errorf("docs/install.md checks the archive with --ignore-missing, which passes when nothing is checked: %s", line)
		}
	}
	blocks := codeBlocks(docs, "sh")
	if len(blocks) == 0 || !strings.Contains(blocks[0], "--certificate-github-workflow-sha") {
		t.Fatal("the first install step doesn't pin the signature to the release's commit")
	}
	var check string
	for _, line := range strings.Split(blocks[0], "\n") {
		if strings.HasPrefix(line, "grep ") {
			check = line
		}
	}
	if check == "" {
		t.Fatal("no archive checksum line in the first install step")
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "archive.tgz"), []byte("archive"), 0o644); err != nil {
		t.Fatal(err)
	}
	// sha256sum of "archive", and of another file the sums list.
	sums := "d1d9c9e1e4c5f4b9e1b2e1d6d8b5c1c4f0a0b0d3e5f6a7b8c9d0e1f2a3b4c5d6  other.tgz\n"
	sumOf := func() string {
		out, err := exec.CommandContext(t.Context(), "sha256sum", filepath.Join(dir, "archive.tgz")).Output()
		if err != nil {
			t.Skip("no sha256sum")
		}
		return strings.Fields(string(out))[0]
	}
	run := func(archive, sums string) error {
		if err := os.WriteFile(filepath.Join(dir, "SUMS"), []byte(sums), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), "bash", "-c", "set -o pipefail; "+check)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "ARCHIVE="+archive, "SUMS=SUMS")
		return cmd.Run()
	}
	good := sumOf() + "  archive.tgz\n" + sums
	if err := run("archive.tgz", good); err != nil {
		t.Errorf("a listed archive failed: %v", err)
	}
	if err := run("renamed.tgz", good); err == nil {
		t.Error("an archive the checksum file doesn't list passed")
	}
	if err := run("archive.tgz", sums); err == nil {
		t.Error("an archive the checksum file doesn't list passed")
	}
}

// The release notes' commands pin the release's commit too, as the install
// page's do.
func TestReleaseNotesPinTheSignatureToTheCommit(t *testing.T) {
	notes := readRepoFile(t, ".goreleaser.yaml")
	verifications := strings.Count(notes, "cosign verify")
	pinned := strings.Count(notes, "--certificate-github-workflow-sha {{ .FullCommit }}")
	if verifications == 0 || pinned != verifications {
		t.Errorf(".goreleaser.yaml has %d cosign verifications, %d pinned to the release's commit", verifications, pinned)
	}
}
