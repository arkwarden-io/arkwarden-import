// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestConformanceExportGoldens checks that every export case of the
// conformance cases, which the packages for other languages vendor, still
// gets its golden document from the command. A change to a fixture or to
// what export writes that leaves a golden behind fails here, and not in the
// packages. Rewrite the goldens by running the cases (see
// conformance/README.md) and review the diff.
func TestConformanceExportGoldens(t *testing.T) {
	for _, env := range []string{"ARKWARDEN_IMPORT_EXPORT_KEY", "GITHUB_ACTOR", "GITHUB_RUN_ID", "GITHUB_JOB", "GITHUB_SERVER_URL", "GITHUB_REPOSITORY", "GITHUB_SHA"} {
		t.Setenv(env, "")
	}
	root := filepath.Join("..", "..", "conformance")
	raw, err := os.ReadFile(filepath.Join(root, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Cases []struct {
			ID      string   `json:"id"`
			Fixture *string  `json:"fixture"`
			Method  string   `json:"method"`
			Args    []string `json:"args"`
			Exit    int      `json:"exit"`
			Golden  string   `json:"golden"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, c := range file.Cases {
		if c.Method != "export" || c.Fixture == nil || c.Golden == "" || c.Exit != 0 {
			continue
		}
		ran++
		t.Run(c.ID, func(t *testing.T) {
			dir := t.TempDir()
			if err := copyTree(filepath.Join(root, "fixtures", *c.Fixture), dir); err != nil {
				t.Fatal(err)
			}
			args := make([]string, 0, len(c.Args))
			for _, a := range c.Args[1:] { // args[0] is the command
				args = append(args, strings.ReplaceAll(a, "{dir}", dir))
			}
			got, err := runExport(t, args...)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join(root, c.Golden))
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Errorf("%s differs from what export writes for the %s fixture: regenerate the golden and the vendored copies", c.Golden, *c.Fixture)
			}
		})
	}
	if ran == 0 {
		t.Fatal("no export cases with a golden")
	}
}

func copyTree(from, to string) error {
	return filepath.WalkDir(from, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(from, path)
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), b, 0o644)
	})
}
