// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A merge checkpoint names files of the stack's merged root and the roots it
// took, which the next merge removes. The output directory can come from a
// repository, so a name that leaves it is an unreadable checkpoint, whoever
// reads it, and nothing it names is removed.
func TestMergeCheckpointNamesStayInOutput(t *testing.T) {
	t.Parallel()
	abs := filepath.Join(t.TempDir(), "victim")
	for name, content := range map[string]string{
		"file outside the stack":    `{"fingerprint":"x","members":[],"merge":{"Merged":true},"files":["../../canary.txt"]}`,
		"absolute file":             `{"fingerprint":"x","members":[],"merge":{"Merged":true},"files":[` + quoteJSON(abs) + `]}`,
		"empty file":                `{"fingerprint":"x","members":[],"merge":{"Merged":true},"files":[""]}`,
		"member outside the output": `{"fingerprint":"x","members":[{"env":"dev","path":"../outside"}],"merge":{"Merged":true}}`,
		"absolute member":           `{"fingerprint":"x","members":[{"env":"dev","path":` + quoteJSON(abs) + `}],"merge":{"Merged":true}}`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			out := filepath.Join(t.TempDir(), "out")
			stack := filepath.Join(out, "aws")
			canary := filepath.Join(filepath.Dir(out), "canary.txt")
			for path, body := range map[string]string{canary: "keep", abs: "keep", filepath.Join(stack, "main.tf"): "x"} {
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			path := mergeCheckpoints.path(out, stack)
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			if c, err := mergeCheckpoints.read(out, stack); err == nil || c != nil {
				t.Errorf("read: %v, %v, want an error", c, err)
			}
			var cache checkpointCache
			if c, err := cache.merge(out, stack); err == nil || c != nil {
				t.Errorf("cached read: %v, %v, want an error", c, err)
			}
			for _, p := range []string{canary, abs} {
				if _, err := os.Stat(p); err != nil {
					t.Errorf("%s: %v", p, err)
				}
			}
		})
	}
}

// The names a merge records are read back.
func TestMergeCheckpointNamesInsideOutputRead(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	stack := filepath.Join(out, "aws")
	want := mergeCheckpoint{
		Fingerprint: "x",
		Members:     []mergeCheckpointMember{{Env: "dev", Path: "aws/dev/eu-west-2"}, {Env: "prod", Path: "."}},
		Files:       []string{"main.tf", "vars/dev/terraform.tfvars"},
	}
	if err := mergeCheckpoints.write(out, stack, want); err != nil {
		t.Fatal(err)
	}
	got, err := mergeCheckpoints.read(out, stack)
	if err != nil || got == nil || strings.Join(got.Files, ",") != strings.Join(want.Files, ",") || len(got.Members) != 2 {
		t.Errorf("read: %+v, %v", got, err)
	}
}

func quoteJSON(s string) string { return `"` + strings.ReplaceAll(s, `\`, `\\`) + `"` }
