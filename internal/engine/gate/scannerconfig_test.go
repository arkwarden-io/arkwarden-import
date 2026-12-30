// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The scanners never run where a checkov configuration file, which can name
// code for checkov to run, is: they run on a copy without it.
func TestScannersNeverSeeTheRootsCheckovConfig(t *testing.T) {
	for _, name := range []string{".checkov.yaml", ".checkov.yml"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "root")
			writeFiles(t, dir, map[string]string{"main.tf": "", name: "external-checks-dir: [./checks]\n"})
			ran := false
			p := Policy{Scanners: []Scanner{{Name: "checkov", Run: func(_ context.Context, scanned string) ([]Finding, error) {
				ran = true
				if _, err := os.Lstat(filepath.Join(scanned, name)); !os.IsNotExist(err) {
					t.Errorf("the scanner sees %s: %v", name, err)
				}
				return nil, nil
			}}}}
			p.scannersCheck(t.Context(), dir, Check{Passed: true}, nil)
			if !ran {
				t.Error("the scanner didn't run")
			}
			if _, err := os.Lstat(filepath.Join(dir, name)); err != nil {
				t.Errorf("the root lost its file: %v", err)
			}
		})
	}
}

// A conftest.toml in the root neither hides findings nor downloads anything
// into the policies.
func TestConftestIgnoresTheRootsConfig(t *testing.T) {
	path, err := exec.LookPath(ConftestBinary)
	if err != nil {
		t.Skip("conftest isn't installed")
	}
	policies := writePolicies(t, map[string]string{"deny.rego": "package main\n\ndeny contains msg if {\n\tinput.resource\n\tmsg := \"refused\"\n}\n"})
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"main.tf": "resource \"terraform_data\" \"a\" {}\n", "conftest.toml": "combine = true\n"})
	findings, err := conftestScanner(path, []string{policies}).Run(t.Context(), dir)
	if err != nil || len(findings) != 1 || findings[0].Location != "main.tf" {
		t.Errorf("got %v, %v, want the policy's finding in main.tf", findings, err)
	}
	entries, err := fs.ReadDir(os.DirFS(policies), ".")
	if err != nil || len(entries) != 1 {
		t.Errorf("the policy directory changed: %v, %v", entries, err)
	}
}

func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}
