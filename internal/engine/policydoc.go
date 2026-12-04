// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
)

// defaultPolicyVersion is the version the data source writes without being
// told one: a document that has it leaves version out.
const defaultPolicyVersion = "2012-10-17"

// errNotJSONEncode says an argument isn't a jsonencode call, such as a
// reference or a string: there is no policy there to write another way.
var errNotJSONEncode = errors.New("not a jsonencode call")

// policyString is a string of a policy: a literal, or an expression that
// makes one, such as "arn:aws:s3:::${aws_s3_bucket.logs.id}/*" or a
// reference, which stays as written.
type policyString struct {
	// value is the string, if literal.
	value   string
	literal bool
	// src is the expression's source, if not literal.
	src string
}

// policyPrincipal is the principals of one type of a statement.
type policyPrincipal struct {
	typ string
	ids []policyString
}

// policyCondition is a condition of a statement.
type policyCondition struct {
	test, variable string
	values         []policyString
}

// policyStatement is a statement of a policy, as the data source's
// statement block has it: the lists are those of the policy's key, in
// order, and none is empty, as an empty one is a policy the block can't
// write.
type policyStatement struct {
	sid, effect                                  string
	actions, notActions, resources, notResources []policyString
	principals, notPrincipals                    []policyPrincipal
	conditions                                   []policyCondition
	// everyone says Principal is the string "*", not {"AWS": "*"}, which
	// the data source writes for a principal of type * and identifier *.
	everyone, notEveryone bool
}

// policyDoc is a policy as the data source has it.
type policyDoc struct {
	version, id string
	statements  []policyStatement
}

// parsePolicy reads the argument value of jsonencode({...}) as the
// document of an IAM policy: Version, Statement, and Id, which the data
// source has as policy_id. src is the file value is in. It returns why the
// policy can't be written as the data source writes it, exactly, where it
// can't: it never reads what it doesn't know as something else.
func parsePolicy(value hclsyntax.Expression, src []byte) (*policyDoc, error) {
	call, ok := value.(*hclsyntax.FunctionCallExpr)
	if !ok || call.Name != "jsonencode" || len(call.Args) != 1 {
		return nil, errNotJSONEncode
	}
	obj, ok := call.Args[0].(*hclsyntax.ObjectConsExpr)
	if !ok {
		return nil, errors.New("the policy isn't written out as an object")
	}
	items, err := objectItems(obj)
	if err != nil {
		return nil, err
	}
	doc := &policyDoc{}
	for _, key := range sortedKeys(items) {
		switch key {
		case "Version":
			if doc.version, err = literalOf(items[key], "Version"); err != nil {
				return nil, err
			}
			if doc.version != "2008-10-17" && doc.version != defaultPolicyVersion {
				return nil, fmt.Errorf("the Version %q isn't one of the two the data source writes", doc.version)
			}
		case "Id":
			if doc.id, err = literalOf(items[key], "Id"); err != nil {
				return nil, err
			}
			if doc.id == "" {
				return nil, errors.New("the Id is empty, which the data source leaves out")
			}
		case "Statement":
		default:
			return nil, fmt.Errorf("the policy has a key the data source has no argument for: %s", key)
		}
	}
	if doc.version == "" {
		// A policy without a version is one of the 2008 language; the data
		// source writes the 2012 one.
		return nil, errors.New("the policy has no Version, which the data source writes as 2012-10-17")
	}
	statements, ok := items["Statement"]
	if !ok {
		return nil, errors.New("the policy has no Statement")
	}
	var each []hclsyntax.Expression
	switch s := statements.(type) {
	case *hclsyntax.TupleConsExpr:
		each = s.Exprs
	case *hclsyntax.ObjectConsExpr:
		each = []hclsyntax.Expression{s}
	default:
		return nil, errors.New("the Statement isn't written out as a list of statements")
	}
	if len(each) == 0 {
		return nil, errors.New("the Statement is empty, which the data source leaves out")
	}
	sids := map[string]bool{}
	for i, e := range each {
		st, err := parseStatement(e, src)
		if err != nil {
			return nil, fmt.Errorf("statement %d: %w", i+1, err)
		}
		if st.sid != "" {
			if sids[st.sid] {
				return nil, fmt.Errorf("statement %d: the Sid %q is in another statement, which the data source rejects", i+1, st.sid)
			}
			sids[st.sid] = true
		}
		doc.statements = append(doc.statements, st)
	}
	return doc, nil
}

// objectItems returns the items of obj by their keys, which must be
// constants, each once.
func objectItems(obj *hclsyntax.ObjectConsExpr) (map[string]hclsyntax.Expression, error) {
	items := make(map[string]hclsyntax.Expression, len(obj.Items))
	for _, item := range obj.Items {
		key := hclfile.ObjectKey(item.KeyExpr)
		if key == "" {
			return nil, errors.New("a key that isn't a constant")
		}
		if _, ok := items[key]; ok {
			return nil, fmt.Errorf("the key %s is there twice", key)
		}
		items[key] = item.ValueExpr
	}
	return items, nil
}

func sortedKeys(items map[string]hclsyntax.Expression) []string {
	keys := make([]string, 0, len(items))
	for k := range items {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// literalOf returns the constant string expr is.
func literalOf(expr hclsyntax.Expression, what string) (string, error) {
	if t, ok := expr.(*hclsyntax.TemplateExpr); ok {
		if v, ok := hclfile.LiteralString(t); ok {
			return v, nil
		}
	}
	return "", fmt.Errorf("%s isn't a constant string", what)
}

// parseStatement reads one statement. Effect has to be there: the data
// source defaults a missing one to Allow, which a policy that says none
// doesn't.
func parseStatement(expr hclsyntax.Expression, src []byte) (policyStatement, error) {
	var st policyStatement
	obj, ok := expr.(*hclsyntax.ObjectConsExpr)
	if !ok {
		return st, errors.New("the statement isn't written out as an object")
	}
	items, err := objectItems(obj)
	if err != nil {
		return st, err
	}
	for _, key := range sortedKeys(items) {
		value := items[key]
		switch key {
		case "Sid":
			st.sid, err = literalOf(value, "Sid")
			if err == nil && st.sid == "" {
				err = errors.New("the Sid is empty, which the data source leaves out")
			}
		case "Effect":
			st.effect, err = literalOf(value, "Effect")
			if err == nil && st.effect != "Allow" && st.effect != "Deny" {
				err = fmt.Errorf("the Effect %q isn't Allow or Deny", st.effect)
			}
		case "Action":
			st.actions, err = parseStrings(value, src, key)
		case "NotAction":
			st.notActions, err = parseStrings(value, src, key)
		case "Resource":
			st.resources, err = parseStrings(value, src, key)
		case "NotResource":
			st.notResources, err = parseStrings(value, src, key)
		case "Principal":
			st.principals, st.everyone, err = parsePrincipals(value, src, key)
		case "NotPrincipal":
			st.notPrincipals, st.notEveryone, err = parsePrincipals(value, src, key)
		case "Condition":
			st.conditions, err = parseConditions(value, src)
		default:
			err = fmt.Errorf("a key the data source has no argument for: %s", key)
		}
		if err != nil {
			return st, err
		}
	}
	if st.effect == "" {
		return st, errors.New("no Effect, which the data source writes as Allow")
	}
	return st, nil
}

// parseStrings reads a string or a list of strings. Where the value is a
// reference or an expression, it must be one element of a list: alone, it
// could be a list too, which the data source's list argument can't hold.
func parseStrings(expr hclsyntax.Expression, src []byte, what string) ([]policyString, error) {
	if tuple, ok := expr.(*hclsyntax.TupleConsExpr); ok {
		if len(tuple.Exprs) == 0 {
			return nil, fmt.Errorf("%s is empty, which the data source leaves out", what)
		}
		out := make([]policyString, 0, len(tuple.Exprs))
		for _, e := range tuple.Exprs {
			s, err := parseString(e, src, true)
			if err != nil {
				return nil, fmt.Errorf("%s: %w", what, err)
			}
			out = append(out, s)
		}
		return out, nil
	}
	s, err := parseString(expr, src, false)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return []policyString{s}, nil
}

// parseString reads one string: a literal; a quoted template, which stays
// as written; and, in a list, a reference or a "${reference}".
func parseString(expr hclsyntax.Expression, src []byte, inList bool) (policyString, error) {
	text := func() string {
		r := expr.Range()
		return string(src[r.Start.Byte:r.End.Byte])
	}
	switch e := expr.(type) {
	case *hclsyntax.TemplateExpr:
		if v, ok := hclfile.LiteralString(e); ok {
			if v == "" {
				return policyString{}, errors.New("an empty string")
			}
			return policyString{value: v, literal: true}, nil
		}
		s := text()
		// A directive (%{if ...}) makes a string no element of a list is.
		if !strings.HasPrefix(s, `"`) || strings.Contains(s, "%{") {
			return policyString{}, errors.New("a string template the block can't carry as it is")
		}
		return policyString{src: s}, nil
	case *hclsyntax.TemplateWrapExpr, *hclsyntax.ScopeTraversalExpr:
		if !inList {
			return policyString{}, errors.New("a reference where it may be a list, which the data source writes as one")
		}
		if _, ok := e.(*hclsyntax.TemplateWrapExpr); ok && !strings.HasPrefix(text(), `"`) {
			return policyString{}, errors.New("a string template the block can't carry as it is")
		}
		return policyString{src: text()}, nil
	case *hclsyntax.LiteralValueExpr:
		return policyString{}, errors.New("a value that isn't a string")
	}
	return policyString{}, errors.New("a value that isn't a string or a reference")
}

// parsePrincipals reads Principal or NotPrincipal: "*", or a map from a
// type to a string or a list of them. The data source writes the first
// from type * and identifier *, and the type AWS with identifier * as
// {"AWS": "*"}, so they stay apart.
func parsePrincipals(expr hclsyntax.Expression, src []byte, what string) (ps []policyPrincipal, everyone bool, err error) {
	if t, ok := expr.(*hclsyntax.TemplateExpr); ok {
		v, ok := hclfile.LiteralString(t)
		if !ok || v != "*" {
			return nil, false, fmt.Errorf("%s is a string other than \"*\"", what)
		}
		return nil, true, nil
	}
	obj, ok := expr.(*hclsyntax.ObjectConsExpr)
	if !ok {
		return nil, false, fmt.Errorf("%s isn't \"*\" or a map of principals", what)
	}
	items, err := orderedItems(obj)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", what, err)
	}
	if len(items) == 0 {
		return nil, false, fmt.Errorf("%s is empty, which the data source leaves out", what)
	}
	for _, item := range items {
		if item.key == "*" {
			return nil, false, fmt.Errorf("%s has the type *, which the data source writes as \"*\" alone", what)
		}
		ids, err := parseStrings(item.value, src, what+" "+item.key)
		if err != nil {
			return nil, false, err
		}
		ps = append(ps, policyPrincipal{typ: item.key, ids: ids})
	}
	return ps, false, nil
}

// parseConditions reads a Condition: tests, each with variables, each with
// a string or a list of strings. The data source writes a value that is
// no string, such as a bool, as the string it has; a policy that has one
// stays as it is, as the cloud may have kept its type.
func parseConditions(expr hclsyntax.Expression, src []byte) ([]policyCondition, error) {
	obj, ok := expr.(*hclsyntax.ObjectConsExpr)
	if !ok {
		return nil, errors.New("the Condition isn't written out as an object")
	}
	tests, err := orderedItems(obj)
	if err != nil {
		return nil, fmt.Errorf("the Condition: %w", err)
	}
	if len(tests) == 0 {
		return nil, errors.New("the Condition is empty, which the data source leaves out")
	}
	var out []policyCondition
	for _, test := range tests {
		inner, ok := test.value.(*hclsyntax.ObjectConsExpr)
		if !ok {
			return nil, fmt.Errorf("the condition %s isn't written out as an object", test.key)
		}
		variables, err := orderedItems(inner)
		if err != nil {
			return nil, fmt.Errorf("the condition %s: %w", test.key, err)
		}
		if len(variables) == 0 {
			return nil, fmt.Errorf("the condition %s is empty", test.key)
		}
		for _, v := range variables {
			values, err := parseStrings(v.value, src, "the condition "+test.key+" "+v.key)
			if err != nil {
				return nil, err
			}
			out = append(out, policyCondition{test: test.key, variable: v.key, values: values})
		}
	}
	return out, nil
}

type keyed struct {
	key   string
	value hclsyntax.Expression
}

// orderedItems is objectItems in the order the object has them.
func orderedItems(obj *hclsyntax.ObjectConsExpr) ([]keyed, error) {
	items, err := objectItems(obj)
	if err != nil {
		return nil, err
	}
	out := make([]keyed, 0, len(items))
	for _, item := range obj.Items {
		key := hclfile.ObjectKey(item.KeyExpr)
		out = append(out, keyed{key, items[key]})
	}
	return out, nil
}

// The arguments of a statement that the data source replaces &{ with ${ in,
// where the policy has a variable such as ${aws:username}: HCL would read
// ${ as an interpolation, so the block writes &{. Actions, Sids, a
// condition's variable and the other arguments are written as they are.

// blockString returns the tokens of s as the value of an argument of the
// data source, with ${ as &{ if variables, an error if s has an &{ of its
// own, which the data source would make a ${.
func blockString(s policyString, variables bool) (hclwrite.Tokens, error) {
	if s.literal {
		v := s.value
		if variables {
			if strings.Contains(v, "&{") {
				return nil, fmt.Errorf("the string %q has &{, which the data source writes as ${", v)
			}
			v = strings.ReplaceAll(v, "${", "&{")
		}
		return hclwrite.TokensForValue(cty.StringVal(v)), nil
	}
	text := s.src
	if variables && strings.HasPrefix(text, `"`) {
		// A template's $${ is the ${ of a policy variable. $$${ is no
		// template the data source can write.
		if strings.Contains(text, "&{") || strings.Contains(text, "$$$") {
			return nil, fmt.Errorf("the template %s has a sequence the data source can't write as it is", text)
		}
		text = strings.ReplaceAll(text, "$${", "&{")
	}
	tokens := hclfile.ParseExpr(text)
	if tokens == nil {
		return nil, fmt.Errorf("the expression %s can't be carried over", text)
	}
	return tokens, nil
}

// list returns the tokens of strings as a list: on one line for one
// element, one to a line otherwise.
func listTokens(strs []policyString, variables bool) (hclwrite.Tokens, error) {
	elems := make([]hclwrite.Tokens, 0, len(strs))
	for _, s := range strs {
		t, err := blockString(s, variables)
		if err != nil {
			return nil, err
		}
		elems = append(elems, t)
	}
	if len(elems) == 1 {
		return hclwrite.TokensForTuple(elems), nil
	}
	tokens := hclwrite.Tokens{{Type: hclsyntax.TokenOBrack, Bytes: []byte("[")}, {Type: hclsyntax.TokenNewline, Bytes: []byte("\n")}}
	for _, e := range elems {
		tokens = append(tokens, e...)
		tokens = append(tokens, &hclwrite.Token{Type: hclsyntax.TokenComma, Bytes: []byte(",")}, &hclwrite.Token{Type: hclsyntax.TokenNewline, Bytes: []byte("\n")})
	}
	return append(tokens, &hclwrite.Token{Type: hclsyntax.TokenCBrack, Bytes: []byte("]")}), nil
}

// block returns the data source's block for doc, called name.
func (d *policyDoc) block(source, name string, provider hclwrite.Tokens) (*hclwrite.Block, error) {
	b := hclwrite.NewBlock("data", []string{source, name})
	body := b.Body()
	if provider != nil {
		body.SetAttributeRaw("provider", provider)
	}
	if d.version != defaultPolicyVersion {
		body.SetAttributeValue("version", cty.StringVal(d.version))
	}
	if d.id != "" {
		body.SetAttributeValue("policy_id", cty.StringVal(d.id))
	}
	for i, st := range d.statements {
		if i > 0 || len(body.Attributes()) > 0 {
			body.AppendNewline()
		}
		if err := st.write(body.AppendNewBlock("statement", nil).Body()); err != nil {
			return nil, err
		}
	}
	return b, nil
}

// write writes the statement's arguments and blocks.
func (st policyStatement) write(body *hclwrite.Body) error {
	if st.sid != "" {
		body.SetAttributeValue("sid", cty.StringVal(st.sid))
	}
	if st.effect != "Allow" {
		body.SetAttributeValue("effect", cty.StringVal(st.effect))
	}
	lists := []struct {
		name      string
		strs      []policyString
		variables bool
	}{
		{"actions", st.actions, false},
		{"not_actions", st.notActions, false},
		{"resources", st.resources, true},
		{"not_resources", st.notResources, true},
	}
	for _, l := range lists {
		if len(l.strs) == 0 {
			continue
		}
		tokens, err := listTokens(l.strs, l.variables)
		if err != nil {
			return err
		}
		body.SetAttributeRaw(l.name, tokens)
	}
	principals := []struct {
		name     string
		everyone bool
		ps       []policyPrincipal
	}{
		{"principals", st.everyone, st.principals},
		{"not_principals", st.notEveryone, st.notPrincipals},
	}
	for _, p := range principals {
		if p.everyone {
			p.ps = []policyPrincipal{{typ: "*", ids: []policyString{{value: "*", literal: true}}}}
		}
		for _, one := range p.ps {
			body.AppendNewline()
			block := body.AppendNewBlock(p.name, nil).Body()
			block.SetAttributeValue("type", cty.StringVal(one.typ))
			tokens, err := listTokens(one.ids, true)
			if err != nil {
				return err
			}
			block.SetAttributeRaw("identifiers", tokens)
		}
	}
	for _, c := range st.conditions {
		body.AppendNewline()
		block := body.AppendNewBlock("condition", nil).Body()
		block.SetAttributeValue("test", cty.StringVal(c.test))
		block.SetAttributeValue("variable", cty.StringVal(c.variable))
		tokens, err := listTokens(c.values, true)
		if err != nil {
			return err
		}
		block.SetAttributeRaw("values", tokens)
	}
	return nil
}

// traversalTo returns the reference to the json attribute of the data
// source called name.
func policyReference(source, name string) hcl.Traversal {
	return hcl.Traversal{
		hcl.TraverseRoot{Name: "data"}, hcl.TraverseAttr{Name: source},
		hcl.TraverseAttr{Name: name}, hcl.TraverseAttr{Name: "json"},
	}
}
