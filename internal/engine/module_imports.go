// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"github.com/hashicorp/hcl/v2"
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
const importIDsVariable = hclfile.ImportIDsVariable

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
func addImportInput(g *moduleGroup, first *cluster) []byte {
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
	return hclwrite.Format(f.Bytes())
}

// moduleImports lists the imports that the local modules the root in dir
// calls make for it, as the root's import blocks would (see
// hclfile.ModuleImports).
func moduleImports(dir string, files []*hclfile.File) []tfrun.ImportBlock {
	var blocks []tfrun.ImportBlock
	for _, imp := range hclfile.ModuleImports(dir, files) {
		blocks = append(blocks, tfrun.ImportBlock{To: imp.Address, ID: imp.ID})
	}
	return blocks
}
