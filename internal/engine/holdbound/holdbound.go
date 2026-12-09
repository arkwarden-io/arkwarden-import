// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package holdbound gives the providers of a root that terraform init would
// choose the newest release of, with no upper bound, the bound of the hold
// on HashiCorp releases (see package holdlist): for every init, as
// tfrun.Init runs it, and when the engine writes a root. A constraint the
// root already has keeps the text it was written with: the cap on it is an
// override file that exists while init runs.
package holdbound

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"net/http"
	"path/filepath"
	"slices"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/versions"
)

func init() { tfrun.SetPreInit(Dir) }

// Lookup looks up the bound of a HashiCorp provider the hold list lacks
// (see versions.HoldBound), on the registry the run's other lookups use. A
// variable so that a test needs no registry.
var Lookup = func(ctx context.Context, source string) (*version.Version, error) {
	return versions.HoldBound(ctx, http.DefaultClient, "", source)
}

// Of returns the release that a requirement of the provider at source with
// no version of its own must not admit anything newer than before init
// chooses one: nil where ctx's hold is lifted or the provider isn't
// HashiCorp's. It is the hold list's last good release, else the newest
// release the registry dates before the breach, and an error where neither
// is known, as a bound that isn't known can't be left out.
func Of(ctx context.Context, source string) (*version.Version, error) {
	policy := holdlist.From(ctx)
	if policy.Lifted || !holdlist.IsHashiCorp(source) {
		return nil, nil
	}
	if last := policy.LastGood(source); last != nil {
		return last, nil
	}
	return Lookup(ctx, source)
}

// Marker is the version written for a provider before init: only an upper
// bound, which the pin after init recognises (see IsMarker) and replaces.
func Marker(bound *version.Version) string { return "<= " + bound.String() }

// IsMarker reports whether requirement, a provider's literal requirement,
// has exactly the version Files writes for the provider at source: any
// other version is a person's, and stays.
func IsMarker(ctx context.Context, requirement cty.Value, source string) bool {
	v := requirement.GetAttr("version")
	if v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
		return false
	}
	bound, err := Of(ctx, source)
	return err == nil && bound != nil && v.AsString() == Marker(bound)
}

// Dir bounds the providers of the root in dir for the init that follows:
// it gives a requirement of a HashiCorp provider without a version the
// upper bound of Marker (see Files), writing the files it changed, and
// writes, to the override file tfrun.HoldOverrideFile, the caps of the
// constraints the root has (see capped) and the bounds of the HashiCorp
// providers that only the modules it calls require, or that its resources
// imply, which no requirement of the root names (see treeRequirements).
// Terraform merges the override over the root's own requirements. The
// function it returns removes the override: the bound holds the init alone,
// so the root's files, and any copy of them, keep the constraints as they
// were written. It fails where it can't bound a provider, as init would
// choose its release with no bound.
func Dir(ctx context.Context, dir string) (release func(), err error) {
	nothing := func() {}
	if holdlist.From(ctx).Lifted {
		return nothing, nil
	}
	// What a run that was stopped left behind isn't the root's.
	if err := removeOverride(dir); err != nil {
		return nil, err
	}
	if err := refuseRequirementOverrides(dir); err != nil {
		return nil, err
	}
	files, err := hclfile.ConfigFiles(dir)
	if err != nil {
		return nil, err
	}
	changed, err := Files(ctx, files)
	if err != nil {
		return nil, err
	}
	requirements, err := capped(ctx, files)
	if err != nil {
		return nil, err
	}
	more, err := treeRequirements(ctx, dir, requirements)
	if err != nil {
		return nil, err
	}
	for _, f := range changed {
		if err := f.Save(); err != nil {
			return nil, err
		}
	}
	requirements = append(requirements, more...)
	if len(requirements) == 0 {
		return nothing, nil
	}
	if err := writeOverride(dir, requirements); err != nil {
		_ = removeOverride(dir)
		return nil, err
	}
	return func() { _ = removeOverride(dir) }, nil
}

// Files gives every requirement of a HashiCorp provider in the
// required_providers blocks of files that has no version, whatever wrote it,
// the upper bound of Marker, under ctx's hold, and returns the files it
// changed. A requirement with a version, a person's or the shorthand's, and
// one of another publisher, stays. The bound is inserted into the object's
// tokens, so that whatever else the object holds, such as
// configuration_aliases, stays as written. A requirement that isn't an
// object, or whose source isn't a literal string, can't be bounded: it
// stops the run, as init would choose its release with no bound.
func Files(ctx context.Context, files []*hclfile.File) ([]*hclfile.File, error) {
	if holdlist.From(ctx).Lifted {
		return nil, nil
	}
	var changed []*hclfile.File
	for _, f := range files {
		edited := false
		for _, b := range f.Edit().Body().Blocks() {
			if b.Type() != "terraform" {
				continue
			}
			for _, nested := range b.Body().Blocks() {
				if nested.Type() != "required_providers" {
					continue
				}
				attrs := nested.Body().Attributes()
				for _, name := range slices.Sorted(maps.Keys(attrs)) {
					bounded, err := bound(ctx, nested.Body(), name, attrs[name])
					if err != nil {
						return nil, fmt.Errorf("%s: %w", filepath.Base(f.Path), err)
					}
					edited = edited || bounded
				}
			}
		}
		if edited {
			changed = append(changed, f)
		}
	}
	return changed, nil
}

// bound bounds the requirement attr of the provider name in body, if it is
// a HashiCorp provider's and has no version (see Files), and reports whether
// it did.
func bound(ctx context.Context, body *hclwrite.Body, name string, attr *hclwrite.Attribute) (bool, error) {
	tokens := attr.Expr().BuildTokens(nil)
	cantBound := func(why string) error { return unboundable(name, why) }
	expr, diags := hclsyntax.ParseExpression(tokens.Bytes(), "", hcl.InitialPos)
	if diags.HasErrors() {
		return false, cantBound("can't be read")
	}
	if v, diags := expr.Value(nil); !diags.HasErrors() && v.Type() == cty.String {
		return false, nil // the shorthand: a version, of the implied source
	}
	object, ok := expr.(*hclsyntax.ObjectConsExpr)
	if !ok || len(tokens) == 0 || tokens[0].Type != hclsyntax.TokenOBrace {
		return false, cantBound("isn't an object with a source")
	}
	source := "hashicorp/" + name
	for _, item := range object.Items {
		switch hcl.ExprAsKeyword(item.KeyExpr) {
		case "version":
			return false, nil
		case "source":
			v, diags := item.ValueExpr.Value(nil)
			if diags.HasErrors() || v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
				return false, cantBound("has a source that isn't a literal")
			}
			source = v.AsString()
		}
	}
	limit, err := Of(ctx, source)
	if err != nil {
		return false, fmt.Errorf("provider %s: %w", name, err)
	}
	if limit == nil {
		return false, nil
	}
	// The item goes first, after the opening brace's line, ended with a
	// comma whether the object is one line or several.
	item := hclwrite.Tokens{
		{Type: hclsyntax.TokenIdent, Bytes: []byte("version")},
		{Type: hclsyntax.TokenEqual, Bytes: []byte("="), SpacesBefore: 1},
	}
	value := hclwrite.TokensForValue(cty.StringVal(Marker(limit)))
	value[0].SpacesBefore = 1
	item = append(item, value...)
	item = append(item, &hclwrite.Token{Type: hclsyntax.TokenComma, Bytes: []byte(",")})
	newline := &hclwrite.Token{Type: hclsyntax.TokenNewline, Bytes: []byte("\n")}
	at := 1 // after the brace
	if len(tokens) > 1 && (tokens[1].Type == hclsyntax.TokenNewline || tokens[1].Type == hclsyntax.TokenComment && bytes.HasSuffix(tokens[1].Bytes, []byte("\n"))) {
		// The brace's line ends: the item has a line of its own.
		at = 2
		item = append(item, newline)
	} else {
		item = append(hclwrite.Tokens{newline}, item...)
	}
	edited := slices.Concat(tokens[:at], item, tokens[at:])
	body.SetAttributeRaw(name, edited)
	return true, nil
}
