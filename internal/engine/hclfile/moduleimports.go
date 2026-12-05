// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package hclfile

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// ImportIDsVariable is the variable of a generated local module that
// imports its own resources (see ModuleImports): the import ID of each, by
// its name in the module. The module's calls pass it as an argument.
const ImportIDsVariable = "import_ids"

// moduleImportsFile is the file of a module with its import blocks, the
// name of the root's (see rootfile.ImportsFileName).
const moduleImportsFile = "imports.tf"

// ModuleImport is an import a local module makes for a root: the module's
// imports.tf imports the resource, by the ID the call passes in import_ids.
type ModuleImport struct {
	// Address is where the resource is in the root, such as
	// module.logs.aws_s3_bucket.this: where an import block of the root
	// would import it.
	Address string
	// Call is the name of the module call, and Key the name the call's
	// import_ids gives the resource.
	Call, Key string
	// ID is the import ID the call passes.
	ID string
}

// ModuleImports lists the imports that the local modules the root in dir
// calls make for it, as the root's import blocks would: by the IDs the
// calls of files pass as import_ids, sorted by address. Only the modules
// the engine writes with Options.ModuleImports have imports of their own.
func ModuleImports(dir string, files []*File) []ModuleImport {
	var imports []ModuleImport
	targets := map[string]map[string]string{}
	for _, f := range files {
		for _, call := range f.Syntax.Blocks {
			if call.Type != "module" || len(call.Labels) != 1 {
				continue
			}
			ids := ImportIDsOf(call.Body)
			source := StringAttribute(call.Body, "source")
			if len(ids) == 0 || !strings.HasPrefix(source, ".") {
				continue
			}
			module := filepath.Join(dir, filepath.FromSlash(source))
			if _, ok := targets[module]; !ok {
				targets[module] = moduleImportTargets(module)
			}
			for key, to := range targets[module] {
				if id, ok := ids[key]; ok {
					imports = append(imports, ModuleImport{Address: "module." + call.Labels[0] + "." + to, Call: call.Labels[0], Key: key, ID: id})
				}
			}
		}
	}
	sort.Slice(imports, func(i, j int) bool { return imports[i].Address < imports[j].Address })
	return imports
}

// ModuleImportTargets returns where the imports of the local modules the
// root in dir calls import into, by resource type and import ID, as
// ImportTargets does for the root's own import blocks.
func ModuleImportTargets(dir string, files []*File) map[string]string {
	targets := map[string]string{}
	for _, imp := range ModuleImports(dir, files) {
		targets[AddressType(imp.Address)+"\x00"+imp.ID] = imp.Address
	}
	return targets
}

// ImportIDsOf returns the import_ids a module call passes, as literals.
func ImportIDsOf(call *hclsyntax.Body) map[string]string {
	attr, ok := call.Attributes[ImportIDsVariable]
	if !ok {
		return nil
	}
	obj, ok := attr.Expr.(*hclsyntax.ObjectConsExpr)
	if !ok {
		return nil
	}
	ids := map[string]string{}
	for _, item := range obj.Items {
		key, kok := ConstantString(item.KeyExpr)
		if !kok {
			// A key written as a bare name.
			key = ObjectKey(item.KeyExpr)
		}
		if value, vok := ConstantString(item.ValueExpr); key != "" && vok {
			ids[key] = value
		}
	}
	return ids
}

// moduleImportTargets returns the resources the module in dir imports, by
// the key it reads their import ID from in import_ids: "<type>.<name>".
func moduleImportTargets(dir string) map[string]string {
	src, err := os.ReadFile(filepath.Join(dir, moduleImportsFile))
	if err != nil {
		return nil
	}
	f, err := Parse(moduleImportsFile, src)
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
