// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const canaryValue = "CANARY-5f3a91c2d7e84b06"

// writeTree writes files, by path relative to base.
func writeTree(t *testing.T, base string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(base, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// The file the docs tell people to put secret values in, git-ignored as the
// import's own .gitignore ignores every .tfvars file, doesn't fail the
// secrets check, and the scanners don't read it; no other file is spared,
// and the same values in the configuration still fail.
func TestSecretsCheckLeavesTheGitIgnoredSecretsFileAlone(t *testing.T) {
	t.Parallel()
	values := `db_password = "` + canaryValue + `"` + "\n"
	for _, tc := range []struct {
		name    string
		files   map[string]string // under out/aws/root; .gitignore at out/
		ignore  string            // the content of out/.gitignore
		wantNot string            // a file the check must not name, "" for none
		fails   []string          // files the check must name
	}{
		{name: "ignored by *.tfvars, as an import writes it", ignore: "*.tfvars\n.terraform/\n", files: map[string]string{SecretsFile: values}},
		{name: "ignored by its name", ignore: "secrets.auto.tfvars\n", files: map[string]string{SecretsFile: values}},
		{name: "ignored by its name, in a file with CRLF line ends", ignore: "# keys\r\nsecrets.auto.tfvars\r\n", files: map[string]string{SecretsFile: values}},
		{name: "an anchored pattern of a directory above", ignore: "/secrets.auto.tfvars\n", files: map[string]string{SecretsFile: values}, fails: []string{SecretsFile}},
		{name: "not ignored", ignore: ".terraform/\n", files: map[string]string{SecretsFile: values}, fails: []string{SecretsFile}},
		{name: "no .gitignore", files: map[string]string{SecretsFile: values}, fails: []string{SecretsFile}},
		{name: "ignored, then not", ignore: "*.tfvars\n!secrets.auto.tfvars\n", files: map[string]string{SecretsFile: values}, fails: []string{SecretsFile}},
		{name: "an ignore that is for another file", ignore: "*.tfstate\nnotes.tfvars\n", files: map[string]string{SecretsFile: values}, fails: []string{SecretsFile}},
		{name: "another auto.tfvars file", ignore: "*.tfvars\n", files: map[string]string{"prod.auto.tfvars": values}, fails: []string{"prod.auto.tfvars"}},
		{name: "terraform.tfvars", ignore: "*.tfvars\n", files: map[string]string{"terraform.tfvars": values}, fails: []string{"terraform.tfvars"}},
		{name: "the file in a subdirectory", ignore: "*.tfvars\n", files: map[string]string{"vars/" + SecretsFile: values}, fails: []string{"vars/" + SecretsFile}},
		{name: "the value in the configuration too", ignore: "*.tfvars\n", files: map[string]string{SecretsFile: values, "main.tf": `locals { p = "` + canaryValue + `" }` + "\n"}, fails: []string{"main.tf"}, wantNot: SecretsFile},
		{name: "a link in its place", ignore: "*.tfvars\n", files: map[string]string{"elsewhere.txt": values}, fails: []string{"elsewhere.txt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := t.TempDir()
			root := filepath.Join(out, "aws", "root")
			writeTree(t, root, tc.files)
			if tc.ignore != "" {
				writeTree(t, out, map[string]string{".gitignore": tc.ignore})
			}
			if tc.name == "a link in its place" {
				if err := os.Symlink("elsewhere.txt", filepath.Join(root, SecretsFile)); err != nil {
					t.Skipf("no symbolic links here: %v", err)
				}
			}
			check, err := scanSecrets(root, []string{canaryValue})
			if err != nil {
				t.Fatal(err)
			}
			if check.Passed != (len(tc.fails) == 0) {
				t.Fatalf("passed %v, details %q, want it to fail for %v", check.Passed, check.Details, tc.fails)
			}
			for _, f := range tc.fails {
				if !strings.Contains(strings.Join(check.Details, "\n"), f) {
					t.Errorf("details %q don't name %s", check.Details, f)
				}
			}
			if tc.wantNot != "" && strings.Contains(strings.Join(check.Details, "\n"), tc.wantNot) {
				t.Errorf("details %q name %s, which is spared", check.Details, tc.wantNot)
			}
			if strings.Contains(strings.Join(check.Details, "\n"), canaryValue) {
				t.Errorf("details %q hold the value", check.Details)
			}
		})
	}
}

// With the secrets file left alone, the scanners aren't run: they are other
// people's code, and it holds the values.
func TestScannersDontReadTheSecretsFile(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	root := filepath.Join(out, "aws", "root")
	writeTree(t, root, map[string]string{SecretsFile: `x = "1"` + "\n"})
	writeTree(t, out, map[string]string{".gitignore": "*.tfvars\n"})
	got := Policy{}.scannersCheck(t.Context(), root, Check{Name: CheckSecrets, Passed: true}, nil)
	if !got.Skipped || got.Reason != ReasonNotRun || !strings.Contains(strings.Join(got.Details, " "), SecretsFile) {
		t.Errorf("scanners: skipped %v, reason %q, details %q", got.Skipped, got.Reason, got.Details)
	}
}
