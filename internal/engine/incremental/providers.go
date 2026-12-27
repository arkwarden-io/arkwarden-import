// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package incremental

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
)

// signIn are the provider arguments and blocks that say who Terraform
// signs in as, not what it plans.
var signIn = []string{"alias", "allowed_account_ids", "assume_role", "assume_role_with_web_identity", "profile"}

// providerDifferences returns where the root's files configure a provider
// other than staging's do, as `providers.tf: provider "aws": default_tags`,
// so that staging's plan doesn't stand for the root's. Values are compared
// with the locals each side declares; one that can't be told without
// Terraform, such as a variable or a call of a function, is compared as
// written, so it differs from a literal. A second configuration the root
// doesn't have yet is added to it from its own, and isn't compared.
func providerDifferences(root, staging []*hclfile.File) []string {
	rootBlocks, stagingBlocks := providerBlocks(root), providerBlocks(staging)
	var differences []string
	for key, planned := range stagingBlocks {
		own, ok := rootBlocks[key]
		if !ok {
			// A provider the root has no block for gets staging's.
			name, alias, _ := strings.Cut(key, ".")
			configured, _ := rootProviders(root)
			if alias == "" && configured[name] {
				differences = append(differences, fmt.Sprintf("provider %q has no default configuration", name))
			}
			continue
		}
		var names []string
		for name := range own.arguments {
			if own.arguments[name] != planned.arguments[name] {
				names = append(names, name)
			}
		}
		for name := range planned.arguments {
			if _, ok := own.arguments[name]; !ok {
				names = append(names, name)
			}
		}
		if len(names) > 0 {
			slices.Sort(names)
			differences = append(differences, fmt.Sprintf("%s: provider %q: %s", own.file, strings.TrimSuffix(key, "."), strings.Join(names, ", ")))
		}
	}
	slices.Sort(differences)
	return differences
}

// providerBlock is a provider block: the file it is in, and its arguments
// and nested blocks, as text, by name.
type providerBlock struct {
	file      string
	arguments map[string]string
}

// providerBlocks returns the provider blocks of files, by name and alias,
// as aws. and aws.without_default_tags.
func providerBlocks(files []*hclfile.File) map[string]providerBlock {
	locals := map[string]cty.Value{}
	for _, f := range files {
		for _, b := range f.Syntax.Blocks {
			if b.Type != "locals" {
				continue
			}
			for name, attr := range b.Body.Attributes {
				if v, diags := attr.Expr.Value(nil); !diags.HasErrors() {
					locals[name] = v
				}
			}
		}
	}
	ctx := &hcl.EvalContext{Variables: map[string]cty.Value{"local": cty.ObjectVal(locals)}}
	blocks := map[string]providerBlock{}
	for _, f := range files {
		for _, b := range f.Syntax.Blocks {
			if b.Type != "provider" || len(b.Labels) != 1 {
				continue
			}
			alias := hclfile.StringAttribute(b.Body, "alias")
			blocks[b.Labels[0]+"."+alias] = providerBlock{file: filepath.Base(f.Path), arguments: bodyText(b.Body, f.Src, ctx)}
		}
	}
	return blocks
}

// bodyText returns the arguments and nested blocks of body, a provider's
// or a nested block's, as text, by name, but for those of signIn.
func bodyText(body *hclsyntax.Body, src []byte, ctx *hcl.EvalContext) map[string]string {
	text := map[string]string{}
	for name, attr := range body.Attributes {
		if v, diags := attr.Expr.Value(ctx); !diags.HasErrors() && v.IsWhollyKnown() {
			text[name] = string(hclwrite.TokensForValue(v).Bytes())
			continue
		}
		text[name] = "as written: " + strings.Join(strings.Fields(string(attr.Expr.Range().SliceBytes(src))), " ")
	}
	for _, b := range body.Blocks {
		text[b.Type] += fmt.Sprintf("{%q %v}", b.Labels, bodyText(b.Body, src, ctx))
	}
	for _, name := range signIn {
		delete(text, name)
	}
	return text
}
