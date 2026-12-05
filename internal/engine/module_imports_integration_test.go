// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package engine

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// The module calls and imports.tf of a module that imports its own
// resources plan, with Terraform 1.16.1 or later, as imports of every
// instance of the module. The module's resources are terraform_data ones, so
// that no provider, and no cloud, is needed.
//
//	go test -tags integration ./internal/engine/ -run ModuleImportsPlan
func TestModuleImportsPlanWithRealTerraform(t *testing.T) {
	terraform, err := exec.LookPath("terraform")
	if err != nil {
		t.Skip("no terraform on PATH")
	}
	ctx := context.Background()
	v, err := tfrun.BinaryVersion(ctx, terraform)
	if err != nil {
		t.Fatal(err)
	}
	if v.LessThan(tfrun.ModuleImportsMinimum) {
		t.Skipf("terraform %s has no import blocks in modules that import every instance", v)
	}
	dir, module := modularizeImporting(t)
	// The root without what only the aws provider has.
	_, calls, _ := strings.Cut(readFile(t, dir, rootfile.GeneratedFileName), `module "logs"`)
	root := strings.ReplaceAll(`module "logs"`+calls, "tags   = local.tags", "tags   = {}")
	plan := t.TempDir()
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	local := filepath.Join(plan, "modules", "m")
	write(filepath.Join(plan, "main.tf"), strings.ReplaceAll(root, "../../../modules/"+filepath.Base(module), "./modules/m"))
	write(filepath.Join(local, "main.tf"), "resource \"terraform_data\" \"this\" {\n  input = var.bucket\n}\n\nresource \"terraform_data\" \"versioning\" {\n  input = terraform_data.this.id\n}\n")
	variables := readFile(t, module, "variables.tf")
	write(filepath.Join(local, "variables.tf"), variables)
	imports := strings.ReplaceAll(readFile(t, module, rootfile.ImportsFileName), "aws_s3_bucket_versioning.", "terraform_data.")
	write(filepath.Join(local, rootfile.ImportsFileName), strings.ReplaceAll(imports, "aws_s3_bucket.", "terraform_data."))
	write(filepath.Join(local, rootfile.VersionsFileName), readFile(t, module, rootfile.VersionsFileName))
	// The module requires Terraform 1.16.1: it must not plan with less,
	// which the required_version says.
	if !strings.Contains(readFile(t, local, rootfile.VersionsFileName), "1.16.1") {
		t.Fatalf("versions.tf:\n%s", readFile(t, local, rootfile.VersionsFileName))
	}
	// Providers the module's versions.tf names are not needed.
	write(filepath.Join(local, rootfile.VersionsFileName), "terraform {\n  required_version = \">= 1.16.1\"\n}\n")
	for _, args := range [][]string{{"init", "-input=false"}, {"plan", "-refresh=false", "-input=false", "-no-color"}} {
		cmd := exec.CommandContext(ctx, terraform, args...)
		cmd.Dir = plan
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("terraform %s: %v\n%s", args[0], err, out)
		}
		if args[0] == "plan" && !strings.Contains(string(out), "Plan: 4 to import") {
			t.Errorf("terraform plan:\n%s", out)
		}
	}

	// Deleting the module's imports, as the README says, leaves a
	// configuration that plans: the resources are created, as they would be
	// once the imports have done their job and the state lost them.
	if err := os.Remove(filepath.Join(local, rootfile.ImportsFileName)); err != nil {
		t.Fatal(err)
	}
	called := regexp.MustCompile(`(?s)\s*import_ids = \{.*?\}\n`).ReplaceAllString(readFile(t, plan, "main.tf"), "\n")
	write(filepath.Join(plan, "main.tf"), called)
	write(filepath.Join(local, "variables.tf"), regexp.MustCompile(`(?s)\nvariable "import_ids" \{.*?\n\}\n`).ReplaceAllString(variables, ""))
	cmd := exec.CommandContext(ctx, terraform, "plan", "-refresh=false", "-input=false", "-no-color")
	cmd.Dir = plan
	if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "Plan: 4 to add") {
		t.Errorf("terraform plan without the module imports: %v\n%s", err, out)
	}
}
