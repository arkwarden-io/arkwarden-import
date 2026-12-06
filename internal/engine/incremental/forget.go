// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package incremental

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
)

// Forget makes the root in dir forget gone, resources it has that are no
// longer in the cloud (see Existing): it writes a removed block with
// destroy = false for each into the root's moves.tf, beside the blocks
// that file has, and deletes the resource's block and its import block from
// the root's files, so that a plan makes state forget the resource, and
// destroys nothing. It raises the root's required_version to what removed
// blocks need. A failure while writing leaves the root as it was.
//
// A resource that a block of the root which stays still refers to, or
// that has no resource block in the root, is kept: deleting it would leave
// the configuration invalid. Forget returns what it removed, and what it kept
// of gone, each in the order of gone.
func Forget(dir string, gone []rootfile.Import) (forgotten, kept []rootfile.Import, err error) {
	if len(gone) == 0 {
		return nil, nil, nil
	}
	files, err := hclfile.ConfigFiles(dir)
	if err != nil {
		return nil, nil, err
	}
	declared := map[string]bool{}
	for _, f := range files {
		for r := range f.ResourceSyntax() {
			declared[r.Address] = true
		}
	}
	forget := map[string]bool{}
	for _, g := range gone {
		if address := g.Type + "." + g.Name; declared[address] {
			forget[address] = true
		}
	}
	// What a block that stays refers to stays too, and that block's own
	// references with it.
	for changed := true; changed; {
		changed = false
		for address := range referencedBy(files, forget) {
			delete(forget, address)
			changed = true
		}
	}
	for _, g := range gone {
		if forget[g.Type+"."+g.Name] {
			forgotten = append(forgotten, g)
		} else {
			kept = append(kept, g)
		}
	}
	if len(forgotten) == 0 {
		return nil, kept, nil
	}
	restore, err := snapshot(dir, files)
	if err != nil {
		return nil, nil, err
	}
	if err := apply(dir, files, forget, forgotten); err != nil {
		return nil, nil, errors.Join(err, restore())
	}
	return forgotten, kept, nil
}

// saveFile saves an edited file; a test replaces it to make a save fail.
var saveFile = (*hclfile.File).Save

// apply writes a removed block for each of forgotten into moves.tf, and
// deletes the resource and import blocks of forget from files, and raises the
// required_version of dir. It stops at the first failure, leaving what it
// did (see snapshot).
func apply(dir string, files []*hclfile.File, forget map[string]bool, forgotten []rootfile.Import) error {
	if err := writeRemoved(dir, forgotten); err != nil {
		return err
	}
	for _, f := range files {
		blocks := forgetBlocks(f, forget)
		if len(blocks) == 0 {
			continue
		}
		f.RemoveBlocks(blocks)
		if err := saveFile(f); err != nil {
			return err
		}
	}
	return rootfile.RaiseRequiredVersion(dir)
}

// forgetBlocks returns the resource and import blocks of f for the
// addresses of forget.
func forgetBlocks(f *hclfile.File, forget map[string]bool) []*hclwrite.Block {
	var blocks []*hclwrite.Block
	for _, r := range f.Resources() {
		if forget[r.Address] {
			blocks = append(blocks, r.Write)
		}
	}
	for _, imp := range f.Imports() {
		if forget[imp.To] {
			blocks = append(blocks, imp.Write)
		}
	}
	return blocks
}

// snapshot returns a func that puts back what apply may change: moves.tf,
// which it removes again if it wasn't there, and the root's files. A failure part-way must not leave a removed block for a resource
// the root still declares, nor a resource block deleted without one.
func snapshot(dir string, files []*hclfile.File) (restore func() error, err error) {
	type saved struct {
		path    string
		content []byte
		existed bool
	}
	paths := []string{filepath.Join(dir, rootfile.MovesFileName)}
	for _, f := range files {
		if !slices.Contains(paths, f.Path) {
			paths = append(paths, f.Path)
		}
	}
	var all []saved
	for _, path := range paths {
		content, err := os.ReadFile(path)
		switch {
		case err == nil:
			all = append(all, saved{path, content, true})
		case errors.Is(err, fs.ErrNotExist):
			all = append(all, saved{path: path})
		default:
			return nil, err
		}
	}
	return func() error {
		var errs []error
		for _, s := range all {
			if !s.existed {
				if err := os.Remove(s.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
					errs = append(errs, err)
				}
				continue
			}
			if err := fsutil.WriteFile(s.path, s.content, 0o644); err != nil {
				errs = append(errs, err)
			}
		}
		return errors.Join(errs...)
	}, nil
}

// writeRemoved adds to moves.tf of dir a removed block for each of
// forgotten, keeping its moved and removed blocks.
func writeRemoved(dir string, forgotten []rootfile.Import) error {
	moved, err := rootfile.ReadMoves(dir)
	if err != nil {
		return err
	}
	removed, err := rootfile.ReadRemoved(dir)
	if err != nil {
		return err
	}
	for _, g := range forgotten {
		removed = append(removed, rootfile.Removal{From: g.Type + "." + g.Name})
	}
	return rootfile.WriteMoves(dir, moved, removed, nil)
}

// referencedBy returns the addresses of among that a block of files
// refers to, other than the blocks at those addresses, and the import,
// moved and removed blocks, which name resources without using them.
func referencedBy(files []*hclfile.File, among map[string]bool) map[string]bool {
	referenced := map[string]bool{}
	for _, f := range files {
		for _, b := range f.Syntax.Blocks {
			switch b.Type {
			case "import", "moved", "removed":
				continue
			case "resource":
				if len(b.Labels) == 2 && among[b.Labels[0]+"."+b.Labels[1]] {
					continue
				}
			}
			_ = hclsyntax.VisitAll(b, func(n hclsyntax.Node) hcl.Diagnostics {
				if t, ok := n.(*hclsyntax.ScopeTraversalExpr); ok && len(t.Traversal) >= 2 {
					if attr, ok := t.Traversal[1].(hcl.TraverseAttr); ok && among[t.Traversal.RootName()+"."+attr.Name] {
						referenced[t.Traversal.RootName()+"."+attr.Name] = true
					}
				}
				return nil
			})
		}
	}
	return referenced
}

// Addresses returns the addresses of resources, sorted.
func Addresses(resources []rootfile.Import) []string {
	var addresses []string
	for _, r := range resources {
		addresses = append(addresses, r.Type+"."+r.Name)
	}
	sort.Strings(addresses)
	return slices.Compact(addresses)
}
