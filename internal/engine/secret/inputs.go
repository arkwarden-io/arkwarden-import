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
	"github.com/hashicorp/hcl/v2/hclparse"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
)

// InputValues returns the values a plan of the root in dir may give its
// sensitive variables: their defaults, TF_VAR_<name>, and what
// terraform.tfvars, the *.auto.tfvars files (secrets.auto.tfvars among
// them), their .json forms and varFiles set them to. A provider that
// rejects such a value can quote it, so verify and drift collect them
// before they plan and take them out of every error, report and log: the
// state and the plan don't hold a value the plan failed on. Where a
// configuration file or a sensitive argument can't be read, a variable it
// may mark is taken for sensitive. A var file that can't be parsed is
// passed over, as Terraform rejects it too.
func InputValues(dir string, varFiles ...string) []string {
	seen := map[string]bool{}
	names := sensitiveVariables(dir, seen)
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		name, ok := strings.CutPrefix(key, "TF_VAR_")
		if !ok || !names.has(name) {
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
			if names.has(name) {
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

// variableSet is the variables taken for sensitive: those named, or all of
// them where some declaration couldn't be read.
type variableSet struct {
	names map[string]bool
	all   bool
}

func (s variableSet) has(name string) bool { return s.all || s.names[name] }

// sensitiveVariables returns the sensitive variables of the root in dir,
// and adds their defaults to defaults. Every configuration file Terraform
// or OpenTofu reads counts, override files too: a variable any of them
// marks is sensitive.
func sensitiveVariables(dir string, defaults map[string]bool) variableSet {
	set := variableSet{names: map[string]bool{}}
	entries, err := os.ReadDir(dir)
	if err != nil {
		set.all = true
	}
	declared := map[string][]hcl.Expression{}
	parser := hclparse.NewParser()
	for _, e := range entries {
		name := e.Name()
		isJSON := strings.HasSuffix(name, ".tf.json") || strings.HasSuffix(name, ".tofu.json")
		if e.IsDir() || !isJSON && !strings.HasSuffix(name, ".tf") && !strings.HasSuffix(name, ".tofu") {
			continue
		}
		parse := parser.ParseHCLFile
		if isJSON {
			parse = parser.ParseJSONFile
		}
		file, diags := parse(filepath.Join(dir, name))
		if diags.HasErrors() {
			set.all = true
			continue
		}
		content, _, diags := file.Body.PartialContent(&hcl.BodySchema{Blocks: []hcl.BlockHeaderSchema{{Type: "variable", LabelNames: []string{"name"}}}})
		set.all = set.all || diags.HasErrors()
		for _, b := range content.Blocks {
			variable, _, diags := b.Body.PartialContent(&hcl.BodySchema{Attributes: []hcl.AttributeSchema{{Name: "sensitive"}, {Name: "default"}}})
			set.all = set.all || diags.HasErrors()
			if attr, ok := variable.Attributes["sensitive"]; ok && !isFalse(attr.Expr) {
				set.names[b.Labels[0]] = true
			}
			if attr, ok := variable.Attributes["default"]; ok {
				declared[b.Labels[0]] = append(declared[b.Labels[0]], attr.Expr)
			}
		}
	}
	for name, exprs := range declared {
		if set.has(name) {
			for _, expr := range exprs {
				addExpression(expr, defaults)
			}
		}
	}
	return set
}

// isFalse reports whether expr is false as Terraform reads it, which
// converts "false" to a bool too.
func isFalse(expr hcl.Expression) bool {
	v, diags := expr.Value(nil)
	if diags.HasErrors() {
		return false
	}
	v, err := convert.Convert(v, cty.Bool)
	return err == nil && v.IsKnown() && !v.IsNull() && v.False()
}

// addExpression adds the strings and numbers the literal expr holds.
func addExpression(expr hcl.Expression, out map[string]bool) {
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
func addJSONVariables(path string, names variableSet, out map[string]bool) {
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
		if names.has(name) {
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
