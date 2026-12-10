// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
)

var updateGolden = flag.Bool("update", false, "rewrite the golden files in testdata")

// goldenOf joins the files of a root and its module as a golden file does:
// each after a line with its name.
func goldenOf(t *testing.T, files map[string]string, order []string) string {
	t.Helper()
	var b strings.Builder
	for _, name := range order {
		b.WriteString("-- " + name + " --\n" + files[name])
	}
	return b.String()
}

// With Options.ModuleImports, the module imports its own resources, by the
// IDs its calls pass; the root keeps the import blocks of what stays in it.
func TestGoldenModuleImports(t *testing.T) {
	t.Parallel()
	dir, modulesDir := moduleRoot(t, twoBuckets)
	ws := rootWorkspace(t, dir)
	created, changed, _, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, true)
	if err != nil || !changed || len(created) != 1 {
		t.Fatalf("want one module, got created=%v changed=%v err=%v", created, changed, err)
	}
	flushed(t, ws)

	module := created[0]
	got := goldenOf(t, map[string]string{
		"imports.tf":          readFile(t, dir, rootfile.ImportsFileName),
		"generated.tf":        readFile(t, dir, rootfile.GeneratedFileName),
		"module/imports.tf":   readFile(t, module, rootfile.ImportsFileName),
		"module/variables.tf": readFile(t, module, "variables.tf"),
	}, []string{"imports.tf", "generated.tf", "module/imports.tf", "module/variables.tf"})
	// The module's name has a hash of its content.
	got = strings.ReplaceAll(got, filepath.Base(module), "s3_bucket_HASH")

	path := filepath.Join("testdata", "module_imports.golden.txt")
	if *updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("module imports differ from %s (make golden PKG=./internal/engine):\n%s", path, got)
	}

	// The gate and the state reconcile see the module's imports as the
	// root's, at the addresses the root's blocks would have.
	files, err := hclfile.ConfigFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	imports := moduleImports(dir, files)
	var seen []string
	for _, b := range imports {
		seen = append(seen, b.To+"="+b.ID)
	}
	wantSeen := "module.logs.aws_s3_bucket.this=logs module.logs.aws_s3_bucket_versioning.versioning=logs module.state.aws_s3_bucket.this=state module.state.aws_s3_bucket_versioning.versioning=state"
	if strings.Join(seen, " ") != wantSeen {
		t.Errorf("moduleImports = %v", seen)
	}
	if n, err := countImportBlocks(dir); err != nil || n != 5 {
		t.Errorf("countImportBlocks = %d, %v; want the root's one and the modules' four", n, err)
	}
}

// A group whose resources are not all imported by a literal ID stays
// imported by the root.
func TestModuleImportsFallBackToTheRoot(t *testing.T) {
	t.Parallel()
	dir, modulesDir := moduleRoot(t, twoBuckets)
	imports := readFile(t, dir, rootfile.ImportsFileName)
	imports = strings.ReplaceAll(imports, "id = \"logs\"", "identity = { name = \"logs\" }")
	writeConfig(t, dir, rootfile.ImportsFileName, imports)
	ws := rootWorkspace(t, dir)
	created, changed, _, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, true)
	if err != nil || !changed || len(created) != 1 {
		t.Fatalf("created=%v changed=%v err=%v", created, changed, err)
	}
	flushed(t, ws)
	if _, err := os.Stat(filepath.Join(created[0], rootfile.ImportsFileName)); err == nil {
		t.Error("the module has an imports.tf")
	}
	if got := readFile(t, dir, rootfile.ImportsFileName); !strings.Contains(got, "= module.logs.aws_s3_bucket.this") {
		t.Errorf("the root doesn't import into the module:\n%s", got)
	}
	if got := readFile(t, dir, rootfile.GeneratedFileName); strings.Contains(got, importIDsVariable) {
		t.Errorf("a call passes import_ids:\n%s", got)
	}
}

// modularizeImporting modularizes twoBuckets with the modules importing
// their own resources, and returns the root and the module.
func modularizeImporting(t *testing.T) (dir, module string) {
	t.Helper()
	dir, modulesDir := moduleRoot(t, twoBuckets)
	ws := rootWorkspace(t, dir)
	created, changed, _, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, true)
	if err != nil || !changed || len(created) != 1 {
		t.Fatalf("created=%v changed=%v err=%v", created, changed, err)
	}
	flushed(t, ws)
	return dir, created[0]
}

// What the root imports, and where, counts what its modules import, at the
// addresses the root's own blocks would have had: so a root generated again
// finds its resources moved into the calls, and what an incremental import
// already has is not imported twice.
func TestModuleImportsAreTheRootsImportTargets(t *testing.T) {
	t.Parallel()
	dir, _ := modularizeImporting(t)
	got, err := importTargets(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"aws_iam_policy\x00read":            "aws_iam_policy.read",
		"aws_s3_bucket\x00logs":             "module.logs.aws_s3_bucket.this",
		"aws_s3_bucket\x00state":            "module.state.aws_s3_bucket.this",
		"aws_s3_bucket_versioning\x00logs":  "module.logs.aws_s3_bucket_versioning.versioning",
		"aws_s3_bucket_versioning\x00state": "module.state.aws_s3_bucket_versioning.versioning",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("importTargets = %v, want %v", got, want)
	}
	managed, err := ImportedAddresses(dir)
	if err != nil || len(managed) != 5 {
		t.Errorf("ImportedAddresses = %v, %v; want 5", managed, err)
	}
}

// A root all of whose resources go into modules keeps an empty imports.tf,
// which its readers still find.
func TestModuleImportsOfEveryResource(t *testing.T) {
	t.Parallel()
	dir, modulesDir := moduleRoot(t, strings.Replace(twoBuckets, `resource "aws_iam_policy" "read" {
  policy = aws_s3_bucket.logs.arn
}
`, "", 1))
	ws := rootWorkspace(t, dir)
	if _, changed, _, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, true); err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	flushed(t, ws)
	if got := strings.TrimSpace(readFile(t, dir, rootfile.ImportsFileName)); got != "" {
		t.Errorf("imports.tf:\n%s", got)
	}
	managed, err := ImportedAddresses(dir)
	if err != nil || len(managed) != 4 {
		t.Errorf("ImportedAddresses = %v, %v; want 4", managed, err)
	}
	if n, err := countImportBlocks(dir); err != nil || n != 4 {
		t.Errorf("countImportBlocks = %d, %v; want 4", n, err)
	}
}

// A module that imports needs a Terraform that has import blocks in
// modules, and so does the root that calls it.
func TestModuleImportsRequireTerraform(t *testing.T) {
	t.Parallel()
	dir, module := modularizeImporting(t)
	if got := squashed(readFile(t, module, rootfile.VersionsFileName)); !strings.Contains(got, `required_version = ">= 1.16.1"`) {
		t.Errorf("the module's versions.tf:\n%s", got)
	}
	files, err := hclfile.ConfigFiles(dir)
	if err != nil {
		t.Fatal(err)
	}
	if need := rootfile.FeaturesNeed(files); need.String() != "1.16.1" {
		t.Errorf("the root needs Terraform %s, not 1.16.1", need)
	}
}

// Terraform's errors in a module's imports.tf are not about the import
// blocks of the root at the same lines.
func TestByResourceIgnoresTheModulesImportsFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	imports, err := rootfile.ImportsFile([]rootfile.Import{{Type: "aws_vpc", Name: "b", ID: "b"}})
	if err != nil {
		t.Fatal(err)
	}
	importsFile := writeConfig(t, dir, rootfile.ImportsFileName, string(imports))
	generated := writeConfig(t, dir, rootfile.GeneratedFileName, "resource \"aws_vpc\" \"b\" {\n}\n")
	inRoot := tfjson.Diagnostic{Summary: "in the root", Range: &tfjson.Range{Filename: "imports.tf", Start: tfjson.Pos{Line: 2}}}
	inModule := tfjson.Diagnostic{Summary: "in a module", Range: &tfjson.Range{Filename: "../../modules/s3_bucket_ab12cd34/imports.tf", Start: tfjson.Pos{Line: 2}}}
	assigned, general := byResource([]tfjson.Diagnostic{inRoot, inModule}, generated, importsFile)
	if len(assigned["aws_vpc.b"]) != 1 || assigned["aws_vpc.b"][0].Summary != "in the root" || len(general) != 1 {
		t.Errorf("assigned %v, general %v", assigned, general)
	}
}

// The README says to delete what the modules have of their imports too.
func TestReadmeFileDeletesModuleImports(t *testing.T) {
	t.Parallel()
	result := &Result{
		Imported: []rootfile.Import{{Type: "aws_s3_bucket", Name: "logs", ID: "logs"}},
		Modules: []ModuleCall{
			{Name: "logs", Source: "../../../modules/s3_bucket_ab12cd34", ImportIDs: true},
			{Name: "plain", Source: "../../../modules/other"},
			{Name: "declined", Source: "x", ImportIDs: true, Declined: "no"},
		},
	}
	got := string(readmeFile(result))
	want := "3. Delete `imports.tf`: the import blocks have done their job.\n" +
		"4. Delete the imports of the modules that import their own resources, which have done their job too: the `import_ids` argument of each call below, and in each module it calls, `imports.tf` and the `import_ids` variable (a module that other roots call too, once they are applied as well):\n\n" +
		"   - `module.logs`, from `../../../modules/s3_bucket_ab12cd34`\n"
	if !strings.Contains(got, want) {
		t.Errorf("README misses the module step:\n%s", got)
	}
}
