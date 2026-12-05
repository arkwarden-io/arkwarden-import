// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/run"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// importIDsVariable is the variable of a module that imports its own
// resources (see Options.ModuleImports): the import ID of each, by its name
// in the module.
const importIDsVariable = "import_ids"

// assignImportIDs sets the importIDs of the groups whose resources the
// root's imports.tf imports, all by a literal ID alone: those modules import
// themselves. A group with a resource imported by an identity, another
// provider or anything else the block says keeps its imports in the root.
func assignImportIDs(ws *run.Workspace, groups []*moduleGroup) error {
	imports, err := ws.Load(rootfile.ImportsFileName)
	if err != nil {
		return err
	}
	literal := map[string]string{}
	for _, imp := range imports.Imports() {
		body := imp.Syntax.Body
		if _, ok := body.Attributes["id"]; ok && len(body.Attributes) == 2 {
			literal[imp.To] = imp.ID
		}
	}
	for _, g := range groups {
		ids := make([]map[string]string, len(g.clusters))
		for ci, c := range g.clusters {
			ids[ci] = map[string]string{}
			for i, m := range c.members {
				id, ok := literal[m.Address]
				if !ok {
					ids = nil
					break
				}
				ids[ci][c.slots[i]] = id
			}
			if ids == nil {
				break
			}
		}
		g.importIDs = ids
	}
	return nil
}

// addImportInput adds to g the import_ids input its calls pass, and returns
// its imports.tf: an import block for each member of first, by the ID the
// call gives its name.
func addImportInput(g *moduleGroup, first *cluster) ([]byte, error) {
	values := make([]hclwrite.Tokens, len(g.importIDs))
	for ci, ids := range g.importIDs {
		attrs := make(map[string]cty.Value, len(ids))
		for slot, id := range ids {
			attrs[slot] = cty.StringVal(id)
		}
		values[ci] = hclwrite.TokensForValue(cty.MapVal(attrs))
	}
	g.inputs = append(g.inputs, moduleInput{
		variable: importIDsVariable,
		ty:       cty.Map(cty.String),
		what:     "import IDs of the module's resources, by their names in the module, which imports.tf imports them by on the first apply; delete it, and this variable, once they are in state",
		values:   values,
	})
	f := hclwrite.NewEmptyFile()
	for i, m := range first.members {
		if i > 0 {
			f.Body().AppendNewline()
		}
		block := f.Body().AppendNewBlock("import", nil).Body()
		block.SetAttributeTraversal("to", hcl.Traversal{hcl.TraverseRoot{Name: AddressType(m.Address)}, hcl.TraverseAttr{Name: first.slots[i]}})
		block.SetAttributeTraversal("id", hcl.Traversal{hcl.TraverseRoot{Name: "var"}, hcl.TraverseAttr{Name: importIDsVariable}, hcl.TraverseIndex{Key: cty.StringVal(first.slots[i])}})
	}
	return hclwrite.Format(f.Bytes()), nil
}

// moduleImports lists the imports that the local modules the root in dir
// calls make for it, as import blocks of the root would: into
// module.<call>.<type>.<name>, by the IDs the call passes as import_ids,
// sorted by address. Only the modules this engine writes (see
// Options.ModuleImports) have any.
func moduleImports(dir string, files []*hclfile.File) []tfrun.ImportBlock {
	var blocks []tfrun.ImportBlock
	for _, f := range files {
		for _, call := range f.Syntax.Blocks {
			if call.Type != "module" || len(call.Labels) != 1 {
				continue
			}
			ids := importIDsOf(call.Body)
			source, ok := literalString(call.Body.Attributes["source"])
			if len(ids) == 0 || !ok || !strings.HasPrefix(source, ".") {
				continue
			}
			for slot, to := range moduleImportTargets(filepath.Join(dir, filepath.FromSlash(source))) {
				if id, ok := ids[slot]; ok {
					blocks = append(blocks, tfrun.ImportBlock{To: "module." + call.Labels[0] + "." + to, ID: id})
				}
			}
		}
	}
	sort.Slice(blocks, func(i, j int) bool { return blocks[i].To < blocks[j].To })
	return blocks
}

// importIDsOf returns the import_ids a module call passes, as literals.
func importIDsOf(call *hclsyntax.Body) map[string]string {
	attr, ok := call.Attributes[importIDsVariable]
	if !ok {
		return nil
	}
	obj, ok := attr.Expr.(*hclsyntax.ObjectConsExpr)
	if !ok {
		return nil
	}
	ids := map[string]string{}
	for _, item := range obj.Items {
		key, kdiags := item.KeyExpr.Value(nil)
		value, vdiags := item.ValueExpr.Value(nil)
		if kdiags.HasErrors() || vdiags.HasErrors() || key.Type() != cty.String || value.Type() != cty.String || key.IsNull() || value.IsNull() {
			continue
		}
		ids[key.AsString()] = value.AsString()
	}
	return ids
}

// moduleImportTargets returns the resources the module in dir imports, by
// the key it reads their import ID from in import_ids: "<type>.<name>".
func moduleImportTargets(dir string) map[string]string {
	src, err := os.ReadFile(filepath.Join(dir, rootfile.ImportsFileName))
	if err != nil {
		return nil
	}
	f, err := hclfile.Parse(rootfile.ImportsFileName, src)
	if err != nil {
		return nil
	}
	targets := map[string]string{}
	for _, b := range f.Syntax.Blocks {
		if b.Type != "import" {
			continue
		}
		to, ok := b.Body.Attributes["to"]
		if !ok {
			continue
		}
		traversal, diags := hcl.AbsTraversalForExpr(to.Expr)
		if diags.HasErrors() || len(traversal) != 2 {
			continue
		}
		if name, ok := traversal[1].(hcl.TraverseAttr); ok {
			targets[name.Name] = traversal.RootName() + "." + name.Name
		}
	}
	return targets
}

// literalString returns the string a literal attribute holds.
func literalString(attr *hclsyntax.Attribute) (string, bool) {
	if attr == nil {
		return "", false
	}
	v, diags := attr.Expr.Value(nil)
	if diags.HasErrors() || v.Type() != cty.String || v.IsNull() || !v.IsKnown() {
		return "", false
	}
	return v.AsString(), true
}
