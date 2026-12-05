// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	created, changed, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, true)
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
	imports = strings.Replace(imports, "id = \"logs\"", "identity = { name = \"logs\" }", -1)
	writeConfig(t, dir, rootfile.ImportsFileName, imports)
	ws := rootWorkspace(t, dir)
	created, changed, err := modularize(ws, modulesDir, &ModuleRefs{}, nil, bucketSchemas, true)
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
