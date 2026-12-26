// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package envmerge

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The merged root of roots whose sensitive literals differ is valid
// Terraform. It downloads the AWS provider, and reaches no cloud.
//
//	go test -tags integration ./internal/engine/envmerge/ -run SensitiveLiteralsValid
func TestMergedRootOfSensitiveLiteralsValidates(t *testing.T) {
	terraform, err := exec.LookPath("terraform")
	if err != nil {
		t.Skip("no terraform on PATH")
	}
	files, err := mergedRootFiles(mergeStack("aws", mergeProfiles["aws"], sensitiveLiteralRoots(t), rootSchemas))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init", "-backend=false"}, {"validate"}} {
		cmd := exec.CommandContext(t.Context(), terraform, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "TF_IN_AUTOMATION=1", "TF_INPUT=0", "TF_CLI_CONFIG_FILE=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("terraform %s: %v\n%s", strings.Join(args, " "), err, out)
		}
	}
}
