// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package fold

import (
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

// item is an argument or a nested block of a resource, with its skeleton:
// what it is written as, but for the literal values, which stand as their
// type.
type item struct {
	name     string
	skeleton string
}

// leaf is a literal value of a resource, at a place the skeleton says.
type leaf struct {
	// path names where it is: the argument, and what holds it.
	path       []string
	val        cty.Value
	start, end int
}

// walker reads the skeleton and the literal values of a resource's body.
type walker struct {
	src    []byte
	items  []item
	leaves []leaf
	// secret is the first argument that may hold a secret.
	secret string
}

// sensitiveCall reports whether the body calls sensitive().
func (w *walker) sensitiveCall(body *hclsyntax.Body) bool {
	found := false
	_ = hclsyntax.VisitAll(body, func(n hclsyntax.Node) hcl.Diagnostics {
		if call, ok := n.(*hclsyntax.FunctionCallExpr); ok && call.Name == "sensitive" {
			found = true
		}
		return nil
	})
	return found
}

func (w *walker) text(e hclsyntax.Expression) string {
	r := e.Range()
	return string(w.src[r.Start.Byte:r.End.Byte])
}

func (w *walker) checkSecret(name string) {
	if w.secret == "" && secretish.MatchString(name) {
		w.secret = name
	}
}

// walkTop reads the items of the resource's body.
func (w *walker) walkTop(body *hclsyntax.Body) {
	for _, name := range sortedAttributes(body) {
		w.checkSecret(name)
		sk := name + " = " + w.expr([]string{name}, body.Attributes[name].Expr, 0)
		w.items = append(w.items, item{name: name, skeleton: sk})
	}
	counts, seen := map[string]int{}, map[string]int{}
	for _, b := range body.Blocks {
		counts[b.Type]++
	}
	for _, b := range body.Blocks {
		w.items = append(w.items, item{name: b.Type, skeleton: w.block(nil, b, counts, seen)})
	}
}

func sortedAttributes(body *hclsyntax.Body) []string {
	names := make([]string, 0, len(body.Attributes))
	for name := range body.Attributes {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// block reads a nested block: its labels and what it holds. A block type
// that repeats is told apart by its position among them.
func (w *walker) block(parent []string, b *hclsyntax.Block, counts, seen map[string]int) string {
	path := append(slices.Clone(parent), b.Type)
	if counts[b.Type] > 1 {
		path = append(path, strconv.Itoa(seen[b.Type]))
	}
	seen[b.Type]++
	var sb strings.Builder
	fmt.Fprintf(&sb, "block %s", b.Type)
	for _, l := range b.Labels {
		fmt.Fprintf(&sb, " %q", l)
	}
	sb.WriteString(" {")
	for _, name := range sortedAttributes(b.Body) {
		w.checkSecret(name)
		sb.WriteString(name + " = " + w.expr(append(slices.Clone(path), name), b.Body.Attributes[name].Expr, 0) + ";")
	}
	innerCounts, innerSeen := map[string]int{}, map[string]int{}
	for _, inner := range b.Body.Blocks {
		innerCounts[inner.Type]++
	}
	for _, inner := range b.Body.Blocks {
		sb.WriteString(w.block(path, inner, innerCounts, innerSeen) + ";")
	}
	sb.WriteString("}")
	return sb.String()
}

// constant returns the value of e if it holds no reference or call.
func constant(e hclsyntax.Expression) (cty.Value, bool) {
	if len(e.Variables()) > 0 {
		return cty.NilVal, false
	}
	v, diags := e.Value(nil)
	if diags.HasErrors() || !v.IsWhollyKnown() || v.IsNull() {
		return cty.NilVal, false
	}
	return v, true
}

// leafOf records the literal e, whose value is v, and returns its place in
// the skeleton.
func (w *walker) leafOf(path []string, e hclsyntax.Expression, v cty.Value) string {
	r := e.Range()
	w.leaves = append(w.leaves, leaf{path: slices.Clone(path), val: v, start: r.Start.Byte, end: r.End.Byte})
	return "?" + v.Type().GoString()
}

// expr reads the expression of an argument: literal values are leaves, and
// everything else, whatever it holds, is part of the skeleton as written.
// Only a literal, a list or object of literals, and the objects of an
// argument or a merge() of it, are broken into leaves, so that what
// differs is values and nothing a reader would have to work out.
func (w *walker) expr(path []string, e hclsyntax.Expression, depth int) string {
	switch x := e.(type) {
	case *hclsyntax.LiteralValueExpr, *hclsyntax.TemplateExpr, *hclsyntax.TupleConsExpr:
		if v, ok := constant(e); ok {
			return w.leafOf(path, e, v)
		}
	case *hclsyntax.ObjectConsExpr:
		if depth == 0 {
			return w.object(path, x)
		}
		if v, ok := constant(e); ok {
			return w.leafOf(path, e, v)
		}
	case *hclsyntax.FunctionCallExpr:
		if x.Name == "merge" && depth == 0 && !x.ExpandFinal {
			parts := make([]string, len(x.Args))
			for i, a := range x.Args {
				parts[i] = w.expr(path, a, 0)
			}
			return "merge(" + strings.Join(parts, ",") + ")"
		}
	}
	return "text:" + w.text(e)
}

// object reads the keys and values of an object, whose keys are as written.
func (w *walker) object(path []string, o *hclsyntax.ObjectConsExpr) string {
	var sb strings.Builder
	sb.WriteString("{")
	for _, item := range o.Items {
		name := w.text(item.KeyExpr)
		if v, diags := item.KeyExpr.Value(nil); !diags.HasErrors() && v.Type() == cty.String && !v.IsNull() {
			name = v.AsString()
		}
		w.checkSecret(name)
		sb.WriteString(w.text(item.KeyExpr) + "=" + w.expr(append(slices.Clone(path), name), item.ValueExpr, 1) + ",")
	}
	sb.WriteString("}")
	return sb.String()
}

// edits returns the edits that make first, the resource that stays, the
// one that has the for_each.
func (f *fold) edits(first *resource) []edit {
	var out []edit
	label := first.block.LabelRanges[1]
	out = append(out, edit{start: label.Start.Byte, end: label.End.Byte, text: fmt.Sprintf("%q", f.group.Name)})
	replacement := map[int]string{}
	for i := range f.keyed {
		replacement[i] = "each.key"
	}
	for _, fl := range f.fields {
		for _, i := range fl.leaves {
			replacement[i] = "each.value." + fl.name
		}
	}
	indexes := make([]int, 0, len(replacement))
	for i := range replacement {
		indexes = append(indexes, i)
	}
	slices.Sort(indexes)
	for _, i := range indexes {
		l := first.leaves[i]
		out = append(out, edit{start: l.start, end: l.end, text: replacement[i]})
	}
	each := "local." + f.local
	if len(f.fields) == 0 {
		each = f.keySet()
	}
	out = append(out, edit{start: first.block.OpenBraceRange.End.Byte, end: first.block.OpenBraceRange.End.Byte, text: "\n  for_each = " + each + "\n"})
	return out
}

// sortedMembers returns the resources of the fold, by label.
func (f *fold) sortedMembers() []*resource {
	members := slices.Clone(f.members)
	slices.SortFunc(members, func(a, b *resource) int { return strings.Compare(a.label, b.label) })
	return members
}

// keySet renders the for_each of a fold whose keys are all it has: a set of
// them.
func (f *fold) keySet() string {
	var sb strings.Builder
	sb.WriteString("toset([")
	for i, m := range f.sortedMembers() {
		if i > 0 {
			sb.WriteString(", ")
		}
		fmt.Fprintf(&sb, "%q", m.label)
	}
	sb.WriteString("])")
	return sb.String()
}

// locals renders the local the for_each of a fold reads: what each key sets.
func (f *fold) locals() string {
	var sb strings.Builder
	sb.WriteString("locals {\n" + f.local + " = {\n")
	for _, m := range f.sortedMembers() {
		key := m.label
		if !hclsyntax.ValidIdentifier(key) {
			key = strconv.Quote(key)
		}
		sb.WriteString(key + " = {\n")
		for _, fl := range f.fields {
			sb.WriteString(fl.name + " = " + valueText(m.leaves[fl.leaves[0]].val) + "\n")
		}
		sb.WriteString("}\n")
	}
	sb.WriteString("}\n}\n")
	return sb.String()
}
