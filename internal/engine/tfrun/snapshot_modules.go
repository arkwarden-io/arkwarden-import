// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package tfrun

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
)

// modulesDir is where Terraform and OpenTofu download the modules of a
// root, and modulesManifest the file in it that says where each module is.
const (
	modulesDir      = ".terraform/modules"
	modulesManifest = "modules.json"
)

// OverrideModules has every resource of the modules init downloaded into
// dir ignore all changes, as SnapshotOverride has those of the root: a
// resource moved into a module is planned with the module's own
// configuration, which may set what the snapshot holds as the provider
// leaves it, such as the force_detach_policies the iam-role module always
// sets, and the plan of the moves would then update it. It writes an
// override file to the directory of each downloaded module, never to
// another, as a module with a local source is the user's own.
func OverrideModules(dir string) error {
	data, err := os.ReadFile(filepath.Join(dir, modulesDir, modulesManifest)) //nolint:gosec // G304: the private copy's own manifest
	if os.IsNotExist(err) {
		return nil // no modules
	}
	if err != nil {
		return err
	}
	var manifest struct{ Modules []struct{ Dir string } }
	if err := json.Unmarshal(data, &manifest); err != nil {
		return fmt.Errorf("read %s: %w", modulesManifest, err)
	}
	done := map[string]bool{}
	for _, m := range manifest.Modules {
		module := filepath.Clean(filepath.FromSlash(m.Dir))
		rel, err := filepath.Rel(modulesDir, module)
		if err != nil || !filepath.IsLocal(rel) || done[module] {
			continue
		}
		done[module] = true
		path := filepath.Join(dir, module)
		if info, err := os.Lstat(path); err != nil || !info.IsDir() {
			continue
		}
		resources, err := moduleResources(path)
		if err != nil {
			return err
		}
		if len(resources) == 0 {
			continue
		}
		if err := fsutil.WriteFile(filepath.Join(path, SnapshotOverrideFile), SnapshotOverride(resources, nil), 0o600); err != nil {
			return err
		}
	}
	return nil
}

// moduleResources returns the managed resources the configuration files of
// the module in dir declare, as "<type>.<name>", sorted. A file that
// doesn't parse is left out: its resources keep their changes.
func moduleResources(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var resources []string
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || !strings.HasSuffix(name, ".tf") || name == SnapshotOverrideFile {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, name)) //nolint:gosec // G304: a file of a module in the private copy
		if err != nil {
			return nil, err
		}
		file, diags := hclsyntax.ParseConfig(src, name, hcl.InitialPos)
		if diags.HasErrors() || file == nil {
			continue
		}
		body, ok := file.Body.(*hclsyntax.Body)
		if !ok {
			continue
		}
		for _, b := range body.Blocks {
			if b.Type == "resource" && len(b.Labels) == 2 {
				resources = append(resources, b.Labels[0]+"."+b.Labels[1])
			}
		}
	}
	slices.Sort(resources)
	return slices.Compact(resources), nil
}
