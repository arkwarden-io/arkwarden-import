// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package holdbound

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/versions"
)

// requirement is a provider requirement that the override file sets for
// the init: the provider named name in the root's required_providers, of
// source, at version.
type requirement struct{ name, source, version string }

// unboundable is the error of a requirement name that can't be bounded, why
// being what is wrong with it.
func unboundable(name, why string) error {
	return fmt.Errorf("required_providers %s %s, so which release terraform init installs for it can't be held below the breach of HashiCorp's CI: pin its version in the file, or pass --lift-hashicorp-hold once HashiCorp has rotated its keys (see %s)", name, why, versions.VersionsDocs)
}

// capped returns the override of each requirement of a HashiCorp provider
// in the required_providers blocks of files that has a version admitting a
// release above the hold's bound: its constraint with the cap added (see
// holdlist.Bounded). One whose constraint admits none after that fails the
// run, and one that doesn't admit one, such as an exact pin at or below the
// bound, needs none. A requirement without a version is Files's.
func capped(ctx context.Context, files []*hclfile.File) ([]requirement, error) {
	var out []requirement
	for _, f := range files {
		for _, b := range f.Syntax.Blocks {
			if b.Type != "terraform" {
				continue
			}
			for _, nested := range b.Body.Blocks {
				if nested.Type != "required_providers" {
					continue
				}
				for _, name := range slices.Sorted(maps.Keys(nested.Body.Attributes)) {
					r, ok, err := capOf(ctx, name, nested.Body.Attributes[name].Expr)
					if err != nil {
						return nil, fmt.Errorf("%s: %w", filepath.Base(f.Path), err)
					}
					if ok {
						out = append(out, r)
					}
				}
			}
		}
	}
	return out, nil
}

// capOf is capped's for the requirement name whose value is expr: the
// override that holds it, if it needs one.
func capOf(ctx context.Context, name string, expr hclsyntax.Expression) (requirement, bool, error) {
	source := "hashicorp/" + name
	var versionExpr hclsyntax.Expression
	if v, diags := expr.Value(nil); !diags.HasErrors() && !v.IsNull() && v.Type() == cty.String {
		versionExpr = expr // the shorthand: a version, of the implied source
	} else if object, ok := expr.(*hclsyntax.ObjectConsExpr); ok {
		for _, item := range object.Items {
			switch hcl.ExprAsKeyword(item.KeyExpr) {
			case "version":
				versionExpr = item.ValueExpr
			case "source":
				v, diags := item.ValueExpr.Value(nil)
				if diags.HasErrors() || v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
					return requirement{}, false, unboundable(name, "has a source that isn't a literal")
				}
				source = v.AsString()
			}
		}
	}
	if versionExpr == nil {
		return requirement{}, false, nil
	}
	v, diags := versionExpr.Value(nil)
	if diags.HasErrors() || v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
		if holdlist.IsHashiCorp(source) {
			return requirement{}, false, unboundable(name, "has a version that isn't a literal")
		}
		return requirement{}, false, nil
	}
	limit, err := Of(ctx, source)
	if err != nil {
		return requirement{}, false, fmt.Errorf("provider %s: %w", name, err)
	}
	if limit == nil {
		return requirement{}, false, nil
	}
	constraint := v.AsString()
	held, err := tighten(constraint, limit, holdlist.Bounded)
	if err != nil {
		return requirement{}, false, fmt.Errorf("required_providers %s has the version %q, which %w, so no release terraform init installs for it can be held below the breach of HashiCorp's CI: loosen it in the file, or pass --lift-hashicorp-hold once HashiCorp has rotated its keys (see %s)", name, constraint, err, versions.VersionsDocs)
	}
	if held == constraint {
		return requirement{}, false, nil
	}
	return requirement{name: name, source: source, version: held}, true, nil
}

// refuseRequirementOverrides fails where a file of the root that Terraform
// reads as an override sets required_providers: the hold's override would
// be merged over it, and the cap would then be computed from a constraint
// that isn't the one Terraform uses.
func refuseRequirementOverrides(dir string) error {
	paths, err := filepath.Glob(filepath.Join(dir, "*.tf"))
	if err != nil {
		return err
	}
	for _, path := range paths {
		name := filepath.Base(path)
		if name != "override.tf" && !strings.HasSuffix(name, "_override.tf") {
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if bytes.Contains(content, []byte("required_providers")) {
			return unreadable("the root", "has "+name+", an override file that sets required_providers, which isn't read for its providers")
		}
	}
	return nil
}

// writeOverride writes requirements to the override file of the root in dir.
func writeOverride(dir string, requirements []requirement) error {
	file := hclwrite.NewEmptyFile()
	file.Body().AppendUnstructuredTokens(hclwrite.Tokens{{Type: hclsyntax.TokenComment, Bytes: []byte("# Written for terraform init alone, and removed after it: the hold on HashiCorp releases.\n")}})
	block := file.Body().AppendNewBlock("terraform", nil).Body().AppendNewBlock("required_providers", nil)
	slices.SortFunc(requirements, func(a, b requirement) int { return strings.Compare(a.name, b.name) })
	for _, r := range requirements {
		block.Body().SetAttributeValue(r.name, cty.ObjectVal(map[string]cty.Value{
			"source":  cty.StringVal(r.source),
			"version": cty.StringVal(r.version),
		}))
	}
	return os.WriteFile(filepath.Join(dir, tfrun.HoldOverrideFile), hclwrite.Format(file.Bytes()), 0o644)
}

// RemoveLeftover removes the override a run that was stopped during an init
// left in the root in dir, for a run that may not init it again.
func RemoveLeftover(dir string) error { return removeOverride(dir) }

// removeOverride removes the override file of the root in dir, if it has one.
func removeOverride(dir string) error {
	if err := os.Remove(filepath.Join(dir, tfrun.HoldOverrideFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
