// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secret

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
)

// InputValues returns the values a plan of the root in dir may give its
// sensitive variables: their defaults, TF_VAR_<name>, and what
// terraform.tfvars, the *.auto.tfvars files (secrets.auto.tfvars among
// them), their .json forms and varFiles set them to. A provider that
// rejects such a value can quote it, so verify and drift collect them
// before they plan and take them out of every error, report and log: the
// state and the plan don't hold a value the plan failed on. A file that
// can't be read or parsed is passed over, as Terraform rejects it too.
func InputValues(dir string, varFiles ...string) []string {
	files, err := hclfile.ConfigFiles(dir)
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	names := map[string]bool{}
	for _, f := range files {
		for _, b := range f.Syntax.Blocks {
			if b.Type != "variable" || len(b.Labels) != 1 || !isTrue(b.Body.Attributes["sensitive"]) {
				continue
			}
			names[b.Labels[0]] = true
			if def, ok := b.Body.Attributes["default"]; ok {
				addExpression(def.Expr, seen)
			}
		}
	}
	for name := range names {
		value, ok := os.LookupEnv("TF_VAR_" + name)
		if !ok {
			continue
		}
		seen[value] = true
		// A list or a map is given as an HCL expression.
		if t := strings.TrimSpace(value); strings.HasPrefix(t, "[") || strings.HasPrefix(t, "{") {
			if expr, diags := hclsyntax.ParseExpression([]byte(value), "TF_VAR_"+name, hcl.InitialPos); !diags.HasErrors() {
				addExpression(expr, seen)
			}
		}
	}
	paths := slices.Clone(varFiles)
	for _, pattern := range []string{"terraform.tfvars", "terraform.tfvars.json", "*.auto.tfvars", "*.auto.tfvars.json"} {
		found, _ := filepath.Glob(filepath.Join(dir, pattern))
		paths = append(paths, found...)
	}
	for _, path := range paths {
		if strings.HasSuffix(path, ".json") {
			addJSONVariables(path, names, seen)
			continue
		}
		f, err := hclfile.ReadVarFile(path)
		if err != nil || f == nil {
			continue
		}
		for name, attr := range f.Syntax.Attributes {
			if names[name] {
				addExpression(attr.Expr, seen)
			}
		}
	}
	delete(seen, "")
	values := make([]string, 0, len(seen))
	for v := range seen {
		values = append(values, v)
	}
	slices.Sort(values)
	return values
}

// isTrue reports whether attr is set to true.
func isTrue(attr *hclsyntax.Attribute) bool {
	if attr == nil {
		return false
	}
	v, diags := attr.Expr.Value(nil)
	return !diags.HasErrors() && v.Type() == cty.Bool && v.IsKnown() && !v.IsNull() && v.True()
}

// addExpression adds the strings and numbers the literal expr holds.
func addExpression(expr hclsyntax.Expression, out map[string]bool) {
	v, diags := expr.Value(nil)
	if diags.HasErrors() {
		return
	}
	_ = cty.Walk(v, func(_ cty.Path, v cty.Value) (bool, error) {
		if v.IsKnown() && !v.IsNull() {
			switch v.Type() {
			case cty.String:
				out[v.AsString()] = true
			case cty.Number:
				out[v.AsBigFloat().Text('f', -1)] = true
			}
		}
		return true, nil
	})
}

// addJSONVariables adds the strings and numbers the .tfvars.json file at
// path sets the variables of names to.
func addJSONVariables(path string, names, out map[string]bool) {
	src, err := os.ReadFile(path) //nolint:gosec // G304: a var file of the root
	if err != nil {
		return
	}
	var set map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(src)))
	decoder.UseNumber()
	if decoder.Decode(&set) != nil {
		return
	}
	var add func(any)
	add = func(v any) {
		switch v := v.(type) {
		case string:
			out[v] = true
		case json.Number:
			out[v.String()] = true
		case map[string]any:
			for _, sub := range v {
				add(sub)
			}
		case []any:
			for _, sub := range v {
				add(sub)
			}
		}
	}
	for name, v := range set {
		if names[name] {
			add(v)
		}
	}
}

// RedactValue returns v, a decoded JSON value, with the forms replaced in
// its strings and keys.
func RedactValue(v any, forms []string) any {
	out, _ := redactJSON(v, newRedactor(forms))
	return out
}
