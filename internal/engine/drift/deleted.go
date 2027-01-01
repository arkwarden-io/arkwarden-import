// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package drift

import (
	"regexp"
	"slices"
	"strings"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
)

// instanceKeys matches the index of a resource or module instance in an
// address, such as [0] or ["a"].
var instanceKeys = regexp.MustCompile(`\[("(\\.|[^"\\])*"|[^\]]*)\]`)

// deletedAddresses returns the addresses of the managed resources the
// refresh-only plan p says are no longer in the cloud.
func deletedAddresses(p *tfjson.Plan) []string {
	var deleted []string
	for _, rc := range p.ResourceDrift {
		if rc.Mode == tfjson.ManagedResourceMode && rc.Change != nil && rc.Change.Actions.Delete() {
			deleted = append(deleted, rc.Address)
		}
	}
	return deleted
}

// dropImportsOf removes from the configuration of the copy in dir what
// imports the resources deleted: Terraform refuses to plan the import of an
// object that no longer exists, so a root that still has its import blocks
// couldn't be checked. A block with for_each covers instances known only once
// planned, so it goes when any instance of its resource is deleted; the others
// are in the state already. A module call whose module imports one of them
// loses its import_ids.
func dropImportsOf(dir string, deleted []string) error {
	if len(deleted) == 0 {
		return nil
	}
	resources := map[string]bool{}
	for _, address := range deleted {
		resources[instanceKeys.ReplaceAllString(address, "")] = true
	}
	files, err := hclfile.ConfigFiles(dir)
	if err != nil {
		return err
	}
	calls := map[string]bool{}
	for _, imp := range hclfile.ModuleImports(dir, files) {
		if slices.Contains(deleted, imp.Address) {
			calls[imp.Call] = true
		}
	}
	for _, f := range files {
		blocks := f.Edit().Body().Blocks()
		changed := false
		for i, b := range f.Syntax.Blocks {
			switch {
			case b.Type == "module" && len(b.Labels) == 1 && calls[b.Labels[0]]:
				blocks[i].Body().RemoveAttribute(hclfile.ImportIDsVariable)
				changed = true
			case b.Type == "import":
				to, ok := b.Body.Attributes["to"]
				if !ok {
					continue
				}
				rng := to.Expr.Range()
				address := strings.Join(strings.Fields(string(f.Src[rng.Start.Byte:rng.End.Byte])), "")
				gone := slices.Contains(deleted, address)
				if _, each := b.Body.Attributes["for_each"]; each {
					gone = resources[instanceKeys.ReplaceAllString(address, "")]
				}
				if gone {
					f.Edit().Body().RemoveBlock(blocks[i])
					changed = true
				}
			}
		}
		if changed {
			if err := fsutil.WriteFile(f.Path, f.Edit().Bytes(), 0o600); err != nil {
				return err
			}
		}
	}
	return nil
}
