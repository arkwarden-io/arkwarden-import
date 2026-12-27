// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secret

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// What can't be read as not sensitive is taken for sensitive.
func TestInputValuesFailClosed(t *testing.T) {
	const fromEnv, fromDefault = "Env-invented-pw1", "Default-invented-pw2"
	plain := `variable "p" {
  default = "` + fromDefault + `"
}
`
	for name, files := range map[string]map[string]string{
		"string true":        {"main.tf": "variable \"p\" {\n  sensitive = \"true\"\n  default = \"" + fromDefault + "\"\n}\n"},
		"unreadable value":   {"main.tf": "variable \"p\" {\n  sensitive = var.x\n  default = \"" + fromDefault + "\"\n}\n"},
		"override.tf":        {"main.tf": plain, "override.tf": "variable \"p\" {\n  sensitive = true\n}\n"},
		"_override.tf":       {"main.tf": plain, "a_override.tf": "variable \"p\" {\n  sensitive = true\n}\n"},
		".tofu":              {"main.tf": plain, "more.tofu": "variable \"p\" {\n  sensitive = true\n}\n"},
		".tf.json":           {"main.tf": plain, "more.tf.json": `{"variable":{"p":{"sensitive":true}}}`},
		".tf.json only":      {"main.tf.json": `{"variable":{"p":{"sensitive":"true","default":"` + fromDefault + `"}}}`},
		"a file that breaks": {"main.tf": plain, "broken.tf": "variable \"q\" {\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TF_VAR_p", fromEnv)
			dir := t.TempDir()
			for file, content := range files {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			got := InputValues(dir)
			want := []string{fromEnv}
			if name != "a file that breaks" || files["main.tf"] != "" {
				want = append(want, fromDefault)
			}
			for _, v := range want {
				if !slices.Contains(got, v) {
					t.Errorf("InputValues = %q, want %q in it", got, v)
				}
			}
		})
	}
}

func TestInputValuesLeavesOtherVariables(t *testing.T) {
	t.Setenv("TF_VAR_p", "Env-invented-pw1")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte("variable \"p\" {\n  sensitive = \"false\"\n}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := InputValues(dir); len(got) != 0 {
		t.Errorf("InputValues = %q, want none", got)
	}
}
