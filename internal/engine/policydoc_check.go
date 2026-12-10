// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
)

// errNotConstant says a block holds references the check can't read, so
// that it can't say what the data source would write.
var errNotConstant = errors.New("the document refers to values only a plan knows")

// providerJSON writes the policy that the aws_iam_policy_document data
// source of b writes as its json attribute, as the AWS provider's data
// source does (internal/service/iam/policy_document_data_source.go and
// policy_model.go of terraform-provider-aws): the lists of actions,
// resources and identifiers are sets, written as a string where they have
// one element and sorted otherwise; &{ in resources, not_resources,
// identifiers and values is ${; a principal of type * and identifier * is
// the string "*"; conditions of one test and variable are merged. It fails
// with errNotConstant where b has a value that isn't constant.
func providerJSON(b *hclwrite.Block) (map[string]any, error) {
	file, diags := hclsyntax.ParseConfig(hclwrite.Format(b.BuildTokens(nil).Bytes()), "", hcl.InitialPos)
	if diags.HasErrors() || len(file.Body.(*hclsyntax.Body).Blocks) != 1 {
		return nil, errors.New("the data source doesn't parse")
	}
	body := file.Body.(*hclsyntax.Body).Blocks[0].Body
	doc := map[string]any{"Version": defaultPolicyVersion}
	version := defaultPolicyVersion
	if v, ok, err := stringArgument(body, "version"); err != nil {
		return nil, err
	} else if ok {
		doc["Version"], version = v, v
	}
	if v, ok, err := stringArgument(body, "policy_id"); err != nil {
		return nil, err
	} else if ok && v != "" {
		doc["Id"] = v
	}
	var statements []any
	for _, sb := range body.Blocks {
		if sb.Type != "statement" {
			return nil, fmt.Errorf("the data source has a %s block", sb.Type)
		}
		st, err := providerStatement(sb.Body, version)
		if err != nil {
			return nil, err
		}
		statements = append(statements, st)
	}
	if len(statements) > 0 {
		doc["Statement"] = statements
	}
	return doc, nil
}

// providerStatement returns the policy statement an aws_iam_policy_document
// statement block stands for, as the JSON document has it.
func providerStatement(body *hclsyntax.Body, version string) (map[string]any, error) {
	st := map[string]any{}
	if sid, ok, err := stringArgument(body, "sid"); err != nil {
		return nil, err
	} else if ok && sid != "" {
		st["Sid"] = sid
	}
	effect := "Allow"
	if v, ok, err := stringArgument(body, "effect"); err != nil {
		return nil, err
	} else if ok {
		effect = v
	}
	st["Effect"] = effect
	if err := addStatementLists(st, body, version); err != nil {
		return nil, err
	}
	if err := addStatementPrincipals(st, body, version); err != nil {
		return nil, err
	}
	condition, err := statementCondition(body, version)
	if err != nil {
		return nil, err
	}
	if condition != nil {
		st["Condition"] = condition
	}
	return st, nil
}

// addStatementLists sets the actions and resources arguments of body, and
// their negations, in st.
func addStatementLists(st map[string]any, body *hclsyntax.Body, version string) error {
	for _, a := range []struct {
		argument, key string
		variables     bool
	}{
		{"actions", "Action", false}, {"not_actions", "NotAction", false},
		{"resources", "Resource", true}, {"not_resources", "NotResource", true},
	} {
		list, ok, err := listArgument(body, a.argument)
		if err != nil {
			return err
		}
		if !ok || len(list) == 0 {
			continue
		}
		decoded := decodeSet(list)
		if a.variables {
			if decoded, err = replaceVariables(decoded, version); err != nil {
				return err
			}
		}
		st[a.key] = decoded
	}
	return nil
}

// addStatementPrincipals sets the principals blocks of body, and the
// not_principals blocks, in st.
func addStatementPrincipals(st map[string]any, body *hclsyntax.Body, version string) error {
	for _, p := range []struct{ block, key string }{{"principals", "Principal"}, {"not_principals", "NotPrincipal"}} {
		var set [][2]any
		for _, pb := range body.Blocks {
			if pb.Type != p.block {
				continue
			}
			typ, _, err := stringArgument(pb.Body, "type")
			if err != nil {
				return err
			}
			ids, _, err := listArgument(pb.Body, "identifiers")
			if err != nil {
				return err
			}
			replaced, err := replaceVariables(decodeSet(ids), version)
			if err != nil {
				return err
			}
			set = append(set, [2]any{typ, replaced})
		}
		if len(set) > 0 {
			st[p.key] = marshalPrincipals(set)
		}
	}
	return nil
}

// statementCondition returns the Condition of the statement body stands
// for, from its condition blocks, or nil if it has none.
func statementCondition(body *hclsyntax.Body, version string) (map[string]any, error) {
	conditions := map[string]map[string][]string{}
	for _, cb := range body.Blocks {
		if cb.Type != "condition" {
			continue
		}
		test, _, err := stringArgument(cb.Body, "test")
		if err != nil {
			return nil, err
		}
		variable, _, err := stringArgument(cb.Body, "variable")
		if err != nil {
			return nil, err
		}
		values, _, err := listArgument(cb.Body, "values")
		if err != nil {
			return nil, err
		}
		replaced, err := replaceVariables(values, version)
		if err != nil {
			return nil, err
		}
		if conditions[test] == nil {
			conditions[test] = map[string][]string{}
		}
		conditions[test][variable] = append(conditions[test][variable], replaced.([]string)...)
	}
	if len(conditions) == 0 {
		return nil, nil
	}
	raw := map[string]any{}
	for test, vars := range conditions {
		inner := map[string]any{}
		for variable, values := range vars {
			if len(values) == 1 {
				inner[variable] = values[0]
			} else {
				inner[variable] = values
			}
		}
		raw[test] = inner
	}
	return raw, nil
}

// stringArgument returns the constant string argument name of body.
func stringArgument(body *hclsyntax.Body, name string) (string, bool, error) {
	attr, ok := body.Attributes[name]
	if !ok {
		return "", false, nil
	}
	v, diags := attr.Expr.Value(nil)
	if diags.HasErrors() || !v.IsKnown() || v.IsNull() || v.Type() != cty.String {
		return "", false, errNotConstant
	}
	return v.AsString(), true, nil
}

// listArgument returns the constant list of strings argument name of body.
func listArgument(body *hclsyntax.Body, name string) ([]string, bool, error) {
	attr, ok := body.Attributes[name]
	if !ok {
		return nil, false, nil
	}
	v, diags := attr.Expr.Value(nil)
	if diags.HasErrors() || !v.IsKnown() || v.IsNull() || !v.CanIterateElements() {
		return nil, false, errNotConstant
	}
	var out []string
	for it := v.ElementIterator(); it.Next(); {
		_, e := it.Element()
		if !e.IsKnown() || e.IsNull() || e.Type() != cty.String {
			return nil, false, errNotConstant
		}
		out = append(out, e.AsString())
	}
	return out, true, nil
}

// decodeSet is policyDecodeConfigStringList: a set of strings, a string if
// it has one, the strings sorted in reverse otherwise.
func decodeSet(list []string) any {
	set := slices.Clone(list)
	slices.Sort(set)
	set = slices.Compact(set)
	if len(set) == 1 {
		return set[0]
	}
	slices.Reverse(set)
	return set
}

// replaceVariables is dataSourcePolicyDocumentReplaceVarsInList: &{ is ${,
// and a document of the 2008 version can't have &{. A string stays a
// string, a list a list.
func replaceVariables(in any, version string) (any, error) {
	replace := func(s string) (string, error) {
		if version == "2008-10-17" && strings.Contains(s, "&{") {
			return "", fmt.Errorf("found &{ sequence in (%s), which is not supported in document version 2008-10-17", s)
		}
		return strings.ReplaceAll(s, "&{", "${"), nil
	}
	switch v := in.(type) {
	case string:
		return replace(v)
	case []string:
		out := make([]string, len(v))
		for i, s := range v {
			r, err := replace(s)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	}
	return nil, errors.New("not a string or a list of strings")
}

// marshalPrincipals is iamPolicyStatementPrincipalSet.MarshalJSON.
func marshalPrincipals(set [][2]any) any {
	if len(set) == 1 {
		if set[0][0] == "*" {
			switch ids := set[0][1].(type) {
			case string:
				if ids == "*" {
					return "*"
				}
			case []string:
				if len(ids) == 1 && ids[0] == "*" {
					return "*"
				}
			}
		}
	}
	raw := map[string]any{}
	for _, p := range set {
		typ := p[0].(string)
		switch ids := p[1].(type) {
		case []string:
			switch have := raw[typ].(type) {
			case nil:
				raw[typ] = slices.Clone(ids)
			case string:
				raw[typ] = append([]string{have}, ids...)
			case []string:
				raw[typ] = append(have, ids...)
			}
		case string:
			switch have := raw[typ].(type) {
			case nil:
				raw[typ] = ids
			case string:
				raw[typ] = []string{have, ids}
			case []string:
				raw[typ] = append(have, ids)
			}
		}
	}
	return raw
}

// policyOf returns the policy that the jsonencode call value writes, if it
// is constant.
func policyOf(value hclsyntax.Expression) (map[string]any, bool) {
	v, diags := value.Value(hclfile.EvalContext)
	if diags.HasErrors() || !v.IsKnown() || v.IsNull() || v.Type() != cty.String {
		return nil, false
	}
	var doc map[string]any
	if err := json.Unmarshal([]byte(v.AsString()), &doc); err != nil {
		return nil, false
	}
	return doc, true
}

// samePolicy reports whether two policies, as the JSON of an IAM policy,
// mean the same by what the cloud and the provider treat as the same: the
// order and the repeats of the elements of Action, NotAction, Resource,
// NotResource and the identifiers of a principal, which are sets; a
// string and a list of one; and a Statement that is one statement. It
// tells what else apart, such as Principal "*" and {"AWS": "*"}, a list's
// order in a condition's values, or a value's type.
func samePolicy(a, b map[string]any) bool {
	return reflect.DeepEqual(canonicalPolicy(a), canonicalPolicy(b))
}

func canonicalPolicy(doc map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range doc {
		if k != "Statement" {
			out[k] = v
			continue
		}
		var list []any
		switch s := v.(type) {
		case []any:
			list = s
		default:
			list = []any{s}
		}
		statements := make([]any, 0, len(list))
		for _, e := range list {
			if st, ok := e.(map[string]any); ok {
				statements = append(statements, canonicalStatement(st))
				continue
			}
			statements = append(statements, e)
		}
		out[k] = statements
	}
	return out
}

func canonicalStatement(st map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range st {
		switch k {
		case "Action", "NotAction", "Resource", "NotResource":
			out[k] = canonicalSet(v)
		case "Principal", "NotPrincipal":
			if m, ok := v.(map[string]any); ok {
				principals := map[string]any{}
				for typ, ids := range m {
					principals[typ] = canonicalSet(ids)
				}
				out[k] = principals
			} else {
				out[k] = v
			}
		case "Condition":
			if m, ok := v.(map[string]any); ok {
				tests := map[string]any{}
				for test, vars := range m {
					inner, ok := vars.(map[string]any)
					if !ok {
						tests[test] = vars
						continue
					}
					variables := map[string]any{}
					for variable, values := range inner {
						variables[variable] = canonicalList(values)
					}
					tests[test] = variables
				}
				out[k] = tests
			} else {
				out[k] = v
			}
		default:
			out[k] = v
		}
	}
	return out
}

// canonicalList is a value as a list, a string as a list of one.
func canonicalList(v any) any {
	if s, ok := v.(string); ok {
		return []any{s}
	}
	return v
}

// canonicalSet is a value as a sorted list without repeats.
func canonicalSet(v any) any {
	list, ok := canonicalList(v).([]any)
	if !ok {
		return v
	}
	out := make([]string, 0, len(list))
	for _, e := range list {
		s, ok := e.(string)
		if !ok {
			return v
		}
		out = append(out, s)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
