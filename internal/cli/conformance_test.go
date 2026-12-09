// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// conformanceCase is one entry of conformance/cases.json: the command a
// client must run on a fixture and the document it must get back.
type conformanceCase struct {
	ID      string   `json:"id"`
	Fixture string   `json:"fixture"`
	Args    []string `json:"args"`
	Exit    int      `json:"exit"`
	Golden  string   `json:"golden"`
	Ignore  []string `json:"ignore"`
}

// TestConformanceCases runs every case the packages for other languages run,
// through the command line, and compares each document with its golden as
// data. A fixture or a command that changes a document, such as a run ID
// that is made from the report's content, fails here, not in those packages,
// whose copy of the cases is only updated from this repository.
func TestConformanceCases(t *testing.T) {
	// The run document names the GitHub Actions run it is made in; the
	// goldens are of a run outside CI.
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); name == "CI" || strings.HasPrefix(name, "GITHUB_") {
			t.Setenv(name, "")
			if err := os.Unsetenv(name); err != nil {
				t.Fatal(err)
			}
		}
	}
	dir := filepath.Join("..", "..", "conformance")
	var file struct {
		Cases []conformanceCase `json:"cases"`
	}
	content, err := os.ReadFile(filepath.Join(dir, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(content, &file); err != nil || len(file.Cases) == 0 {
		t.Fatalf("conformance/cases.json: %v", err)
	}
	for _, c := range file.Cases {
		t.Run(c.ID, func(t *testing.T) {
			if c.ID == "version" {
				// Its clouds are the ones the binary was built with
				// (the packages run a build with aws alone).
				t.Skip("depends on the build tags")
			}
			work := t.TempDir()
			if c.Fixture != "" {
				if err := os.CopyFS(work, os.DirFS(filepath.Join(dir, "fixtures", c.Fixture))); err != nil {
					t.Fatal(err)
				}
			}
			args := make([]string, len(c.Args))
			for i, arg := range c.Args {
				args[i] = strings.ReplaceAll(arg, "{dir}", work)
			}
			cmd := NewCmdRoot()
			var stdout bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&bytes.Buffer{})
			cmd.SetArgs(args)
			err := cmd.Execute()
			if got := report.ExitCode(err); got != c.Exit {
				t.Fatalf("exit code %d, want %d: %v", got, c.Exit, err)
			}
			if c.Golden == "" {
				return
			}
			want := conformanceDocument(t, mustRead(t, filepath.Join(dir, c.Golden)), c.Ignore)
			got := conformanceDocument(t, stdout.Bytes(), c.Ignore)
			if !reflect.DeepEqual(got, want) {
				t.Errorf("the document differs from %s (run: go run . %s)\n got: %v\nwant: %v",
					c.Golden, strings.Join(c.Args, " "), got, want)
			}
		})
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return content
}

// conformanceDocument reads a JSON document without the fields a case
// ignores.
func conformanceDocument(t *testing.T, content []byte, ignore []string) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatalf("not a JSON object: %v\n%s", err, content)
	}
	for _, key := range ignore {
		delete(doc, key)
	}
	return doc
}
