// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/secret"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
)

// nestedID is an id argument OpenTofu left out of a nested block: where in
// the source its line goes, and its value.
type nestedID struct {
	offset int
	value  string
}

// restoreNestedIDs puts back, in generated.tf, the id arguments of nested
// blocks OpenTofu leaves out. It leaves out every optional argument called
// id that the provider computes, as a resource's own is no setting, but in
// a block it is one: an Auto Scaling group's launch_template then says
// only which version of a template it doesn't name, which plans no change
// and can't create the group. The values are those the import reads.
// Terraform writes them, so its roots are left alone.
//
// An id goes first in its block, as Terraform writes it, so that where the
// provider lets only one of it and another argument be set, such as a
// launch template's name, repair keeps the same one (see removeRejected).
// If the configuration isn't valid with them, it stays as it was.
//
// It comes after secretVariables: before, a root with a secret Terraform
// withheld, such as an SSM parameter's value, doesn't plan or validate.
func (g *generation) restoreNestedIDs(ctx context.Context) error {
	tofu, err := lockedByTofu(g.dir)
	if err != nil || !tofu {
		return err
	}
	before, err := os.ReadFile(g.generated)
	if err != nil {
		return err
	}
	f, err := hclfile.Parse(g.generated, before)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(f.Syntax.Blocks, func(b *hclsyntax.Block) bool { return len(b.Body.Blocks) > 0 }) {
		return nil
	}
	schemas, err := g.tf.ProvidersSchema(ctx)
	if err != nil {
		return fmt.Errorf("terraform providers schema: %w", err)
	}
	if !lacksNestedID(f, schemas) {
		return nil
	}
	// What an import reads doesn't depend on the configuration: an earlier
	// plan without errors shows it, whatever changed since.
	imported := g.imported
	if g.last != nil {
		imported = g.last.plan
	}
	if imported == nil {
		vars := append(secret.Placeholders(g.result.Secrets), g.r.Secrets.Options()...)
		p, _, diags, err := tfrun.ShowPlan(ctx, g.tf, vars)
		if err != nil {
			return err
		}
		if p == nil {
			logging.Warnf("%s: leaving out the ids OpenTofu left out of nested blocks, as the plan that reads them failed: %s", g.dir, secret.Redact(tfrun.DiagnosticsError(diags).Error(), g.literal))
			return nil
		}
		imported = p
	}
	src := withNestedIDs(f, schemas, imported)
	if bytes.Equal(src, before) {
		return nil
	}
	if f, err = hclfile.Parse(g.generated, src); err != nil {
		return err
	}
	// What the catalogue leaves out stays out.
	OmitArguments(f, withResourceOmissions(g.opts.Omit, g.imports))
	if err := f.Save(); err != nil {
		return err
	}
	if _, err := repair(ctx, g.tf, g.generated, nil); err != nil {
		return err
	}
	out, err := g.tf.Validate(ctx)
	if err != nil {
		return fmt.Errorf("terraform validate: %w", err)
	}
	if !out.Valid {
		logging.Warnf("%s: leaving out the ids OpenTofu left out of nested blocks, as the configuration isn't valid with them", g.dir)
		return fsutil.WriteFile(g.generated, before, 0o644)
	}
	return nil
}

// lockedByTofu reports whether OpenTofu wrote the lock file in dir: it
// records the providers under its own registry.
func lockedByTofu(dir string) (bool, error) {
	lock, err := os.ReadFile(filepath.Join(dir, ".terraform.lock.hcl"))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return bytes.Contains(lock, []byte(`"`+tfrun.TofuBinary.Registry+`/`)), err
}

// omitsNestedID reports whether OpenTofu left the id out of body, a block
// at path of resource type typ, whose id is optional and computed.
func omitsNestedID(schemas *tfjson.ProviderSchemas, typ string, path []string, body *hclsyntax.Body) bool {
	if _, ok := body.Attributes["id"]; ok {
		return false
	}
	s := tfrun.SchemaAttribute(schemas, typ, append(slices.Clone(path), "id"))
	return s != nil && s.Optional && s.Computed && !s.Sensitive && s.AttributeType == cty.String
}

// lacksNestedID reports whether a resource of f has a block that
// omitsNestedID.
func lacksNestedID(f *hclfile.File, schemas *tfjson.ProviderSchemas) bool {
	var lacks func(typ string, path []string, body *hclsyntax.Body) bool
	lacks = func(typ string, path []string, body *hclsyntax.Body) bool {
		return slices.ContainsFunc(body.Blocks, func(b *hclsyntax.Block) bool {
			at := append(slices.Clone(path), b.Type)
			return omitsNestedID(schemas, typ, at, b.Body) || lacks(typ, at, b.Body)
		})
	}
	return slices.ContainsFunc(f.Resources(), func(r hclfile.Resource) bool {
		return lacks(AddressType(r.Address), nil, r.Syntax.Body)
	})
}

// withNestedIDs returns the source of f with the ids its nested blocks
// lack (see omitsNestedID), as the objects plan imports have them.
func withNestedIDs(f *hclfile.File, schemas *tfjson.ProviderSchemas, plan *tfjson.Plan) []byte {
	objects := map[string]any{}
	for _, rc := range plan.ResourceChanges {
		if rc.Change != nil {
			objects[rc.Address] = rc.Change.Before
		}
	}
	var ids []nestedID
	for _, r := range f.Resources() {
		if object, ok := objects[r.Address].(map[string]any); ok {
			ids = append(ids, nestedIDs(schemas, AddressType(r.Address), nil, r.Syntax.Body, object)...)
		}
	}
	slices.SortFunc(ids, func(a, b nestedID) int { return a.offset - b.offset })
	var src bytes.Buffer
	from := 0
	for _, id := range ids {
		src.Write(f.Src[from:id.offset])
		src.WriteString("\nid = ")
		src.Write(hclwrite.TokensForValue(cty.StringVal(id.value)).Bytes())
		from = id.offset
	}
	src.Write(f.Src[from:])
	return src.Bytes()
}

// nestedIDs returns the ids the blocks in body, at path of resource type
// typ, lack, as object, what the import read there, has them. Blocks are
// paired with the objects in order, as OpenTofu writes them, where there
// are as many and what each says as a literal is what its object has.
func nestedIDs(schemas *tfjson.ProviderSchemas, typ string, path []string, body *hclsyntax.Body, object map[string]any) []nestedID {
	byType := map[string][]*hclsyntax.Block{}
	for _, b := range body.Blocks {
		byType[b.Type] = append(byType[b.Type], b)
	}
	var ids []nestedID
	for name, blocks := range byType {
		var elements []any
		switch v := object[name].(type) {
		case []any:
			elements = v
		case map[string]any:
			elements = []any{v}
		}
		if len(elements) != len(blocks) {
			continue
		}
		at := append(slices.Clone(path), name)
		for i, b := range blocks {
			element, ok := elements[i].(map[string]any)
			if !ok || !agrees(b.Body, element) {
				continue
			}
			if id, _ := element["id"].(string); id != "" && omitsNestedID(schemas, typ, at, b.Body) {
				ids = append(ids, nestedID{b.OpenBraceRange.End.Byte, id})
			}
			ids = append(ids, nestedIDs(schemas, typ, at, b.Body, element)...)
		}
	}
	return ids
}

// agrees reports whether every literal string body sets is what object
// has.
func agrees(body *hclsyntax.Body, object map[string]any) bool {
	for name, attr := range body.Attributes {
		if len(attr.Expr.Variables()) > 0 {
			continue
		}
		v, diags := attr.Expr.Value(nil)
		if diags.HasErrors() || v.IsNull() || v.Type() != cty.String || v.AsString() == "" {
			continue
		}
		if has, ok := object[name].(string); !ok || !strings.EqualFold(has, v.AsString()) {
			return false
		}
	}
	return true
}
