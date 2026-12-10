// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package drift

import (
	"fmt"
	"maps"
	"path"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/adapters"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/secret"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// locateInModule finds where the root's code sets c's attribute of a
// resource in a module call, and the edit that takes the cloud's value:
// in the argument of the root's call that the module sets it from, as
// its code says (see moduleTracer), followed through the calls of other
// modules inside it, or, in a curated module, as its adapter's Inverse
// says; then as for a resource's argument (see driftWalk) in that
// argument. Nothing under the modules is edited, but a literal of a
// generated module that calls or environments share (see promoteLiteral).
func (e *driftEditor) locateInModule(cfg *driftConfig, c *Change) codeSource {
	calls, resource, key, ok := splitModuleAddress(c.Address)
	if !ok {
		return moduleReason(c, "its address can't be read: edit the call by hand")
	}
	l := &moduleLocation{e: e, cfg: cfg, c: c, calls: calls, resource: resource, key: key}
	if src := l.resolveCalls(); src != nil {
		return *src
	}
	if c.Kind == Deleted {
		return l.callSource("deleted in the cloud: change the call by hand, or apply to create it again")
	}
	l.steps = splitPath(c.Attribute, e.pathValues(c.Address)...)
	if len(l.steps) == 0 || l.steps[0].isIndex {
		return l.callSource("edit the call by hand")
	}
	tr, src := l.traceModule()
	if src != nil {
		return *src
	}
	rest, src := l.traceUp(&tr)
	if src != nil {
		return *src
	}
	slices.Reverse(tr.via)
	return l.editCall(tr, rest)
}

// moduleLocation is what locateInModule knows of one change in a module
// call: the chain of calls its address goes through, with their blocks
// and modules, and the steps of the attribute.
type moduleLocation struct {
	e        *driftEditor
	cfg      *driftConfig
	c        *Change
	calls    []moduleStep
	blocks   []driftBlock
	mods     []*driftModule
	resource string
	key      instanceKey
	steps    []pathStep
}

// moduleTrace is where a module sets the attribute: the call level of
// the module (the innermost, or the curated one it is in), the adapter
// of a curated one, what traced back from it and how, for the report.
type moduleTrace struct {
	level   int
	adapter *adapters.Adapter
	t       traced
	via     []string
}

// moduleReason is the source of a change in a module call that is left
// to be edited by hand, for the reason.
func moduleReason(c *Change, reason string) codeSource {
	return codeSource{Kind: sourceModule, Reason: "in the module call " + c.ModuleAddress + ": " + reason}
}

// callSource is the source of the change left to be edited by hand at
// the root's call of the module, for the reason.
func (l *moduleLocation) callSource(reason string) codeSource {
	src := moduleReason(l.c, reason)
	src.File, src.Range = l.blocks[0].file, l.blocks[0].b.DefRange()
	return src
}

// resolveCalls finds the block and module of each call in the address,
// or says why one can't be found.
func (l *moduleLocation) resolveCalls() *codeSource {
	l.blocks = make([]driftBlock, len(l.calls))
	l.mods = make([]*driftModule, len(l.calls))
	parent := l.cfg
	for i, call := range l.calls {
		b, ok := parent.calls[call.name]
		if !ok {
			src := moduleReason(l.c, "the code has no block for module."+call.name+": edit it by hand")
			return &src
		}
		l.blocks[i] = b
		if l.mods[i] = l.e.modules[moduleKey(l.calls[:i+1])]; l.mods[i] == nil {
			reason := "modules.json doesn't list the module, so what it sets can't be told: change the call by hand"
			if why := l.e.unreadModule(moduleKey(l.calls[:i+1])); why != "" {
				reason = why + ", so what it sets can't be told: change the call by hand"
			}
			src := moduleReason(l.c, reason)
			src.File, src.Range = l.blocks[0].file, l.blocks[0].b.DefRange()
			return &src
		}
		parent = l.mods[i].cfg
	}
	return nil
}

// traceModule finds the module that sets the attribute, the innermost
// or the curated one it is in, and traces the attribute back to the
// variable the module sets it from, or says why it can't be.
func (l *moduleLocation) traceModule() (moduleTrace, *codeSource) {
	tr := moduleTrace{level: len(l.calls) - 1}
	for i := range l.calls {
		if tr.adapter = curatedAdapter(l.blocks[i].b, l.e.adapters); tr.adapter != nil {
			return l.traceCurated(tr, i)
		}
	}
	return l.traceUncurated(tr)
}

// traceCurated traces the attribute back through the Inverse of the
// adapter of the curated module at the call level i.
func (l *moduleLocation) traceCurated(tr moduleTrace, i int) (moduleTrace, *codeSource) {
	adapter := tr.adapter
	var inner strings.Builder
	for j := i + 1; j < len(l.calls); j++ {
		if hasInstances(l.blocks[j].b) {
			src := l.callSource("its module, " + adapter.Source + ", calls module." + l.calls[j].name + " for several instances: edit the call by hand")
			return tr, &src
		}
		inner.WriteString("module." + l.calls[j].name + ".")
	}
	inner.WriteString(l.resource)
	if tr.t = inverseTrace(adapter, inner.String(), l.key, l.steps); tr.t.reason != "" {
		src := l.callSource(tr.t.reason + ": edit the call by hand")
		return tr, &src
	}
	tr.via = append(tr.via, fmt.Sprintf("%s %s: %s.%s from %s", adapter.Source, adapter.Version, inner.String(), pathText(l.steps[:tr.t.at]), inputText(tr.t)))
	tr.level = i
	return tr, nil
}

// traceUncurated traces the attribute back through the code of the
// innermost module, which may be a literal the root's call can share.
func (l *moduleLocation) traceUncurated(tr moduleTrace) (moduleTrace, *codeSource) {
	m := l.mods[tr.level]
	b, ok := m.cfg.blocks[l.resource]
	if !ok {
		src := l.callSource("the module " + m.dir + " has no block for " + l.resource + ": edit it by hand")
		return tr, &src
	}
	mt := &moduleTracer{m: m, steps: l.steps, block: b.b, key: l.key}
	if tr.t = mt.body(b.file, b.b, 0); tr.t.variable == "" {
		if tr.t.literal && len(l.calls) == 1 {
			if src, ok := l.e.promoteLiteral(l.cfg, l.c, l.blocks[0], l.calls[0].name, m, b, tr.t, l.steps); ok {
				return tr, &src
			}
		}
		src := l.e.moduleManual(l.c, m, tr.t)
		return tr, &src
	}
	tr.via = append(tr.via, l.e.viaText(m, tr.t))
	return tr, nil
}

// traceUp follows the variable up through the calls of modules inside
// modules, to the root's, each at its instance's key. It returns the
// steps of the attribute that the root's argument is left to set.
func (l *moduleLocation) traceUp(tr *moduleTrace) ([]pathStep, *codeSource) {
	rest := l.steps[tr.t.at:]
	for i := tr.level; i > 0; i-- {
		callSteps := slices.Concat([]pathStep{{name: tr.t.variable}}, tr.t.sub, rest)
		mt := &moduleTracer{m: l.mods[i-1], steps: callSteps, block: l.blocks[i].b, key: l.calls[i].key}
		if tr.t = mt.body(l.blocks[i].file, l.blocks[i].b, 0); tr.t.variable == "" {
			src := l.e.moduleManual(l.c, l.mods[i-1], tr.t)
			return nil, &src
		}
		tr.via = append(tr.via, l.e.viaText(l.mods[i-1], tr.t))
		rest = callSteps[tr.t.at:]
	}
	return rest, nil
}

// editCall walks the root's call, at the argument that the traced
// variable is set from, to the edit that takes the cloud's value.
func (l *moduleLocation) editCall(tr moduleTrace, rest []pathStep) codeSource {
	t, b := tr.t, l.blocks[0]
	w := &driftWalk{e: l.e, cfg: l.cfg, c: l.c, file: b.file, f: b.f, address: "module." + l.calls[0].name, res: l.e.resources[l.c.Address]}
	w.steps = slices.Concat([]pathStep{{name: t.variable}}, t.sub, rest)
	w.mod = &callWalk{module: l.mods[0], adapter: tr.adapter, prefix: l.steps[:len(l.steps)-len(rest)], offset: 1 + len(t.sub)}
	if tr.level > 0 {
		w.mod.adapter = nil
	}
	var src codeSource
	if hasInstances(b.b) {
		src = w.instance(b.b, l.calls[0].key)
	} else {
		src = w.body(b.b, nil, 0)
	}
	src.Module = strings.Join(tr.via, "; ")
	if src.Edit == nil && src.Reason != "" {
		src.Reason = "the module call " + l.c.ModuleAddress + " sets it from its argument " + pathText(slices.Concat([]pathStep{{name: t.variable}}, t.sub)) + ": " + src.Reason
		if other := otherArgumentWithKey(b.b, t.variable, l.steps, l.c); tr.adapter != nil && other != "" && strings.Contains(src.Reason, "doesn't have the key") {
			src.Reason += "; the call's argument " + other + " has the key, which the module may give this resource from there and others too: remove it from there if no resource should have it, else edit it by hand"
		}
	}
	return src
}

// moduleManual is the source of a change whose value the module m sets
// in a way t says, that can't be traced back to the call.
func (e *driftEditor) moduleManual(c *Change, m *driftModule, t traced) codeSource {
	src := codeSource{Range: t.rng, Kind: sourceModule}
	if t.file != "" {
		src.File = path.Join(m.dir, t.file)
	}
	switch {
	case t.literal && m.calls > 1:
		src.Reason = fmt.Sprintf("in the module call %s: the module %s sets it to a literal that its %d calls share: edit the module by hand, or make the value a variable of it for each call to set", c.ModuleAddress, m.dir, m.calls)
	case t.literal:
		src.Reason = fmt.Sprintf("in the module call %s: the module %s sets it to a literal: edit it there by hand", c.ModuleAddress, m.dir)
	default:
		src.Reason = fmt.Sprintf("in the module call %s: %s (%s): edit it by hand", c.ModuleAddress, t.reason, m.dir)
	}
	return src
}

// viaText says how the module m gets a value from its variable, as t
// traced it: the file, the line and the expression.
func (e *driftEditor) viaText(m *driftModule, t traced) string {
	text := path.Join(m.dir, t.file) + fmt.Sprintf(":%d", t.rng.Start.Line)
	if f := m.cfg.files[t.file]; f != nil && t.rng.End.Byte <= len(f.Src) && t.rng.Start.Byte < t.rng.End.Byte {
		expr := string(f.Src[t.rng.Start.Byte:t.rng.End.Byte])
		if !strings.Contains(expr, "\n") && len(expr) <= maxSourceExpression {
			text += " " + secret.RedactText(expr, e.forms)
		}
	}
	return text
}

// pathText writes steps as a path, such as tags or rule[0].status.
func pathText(steps []pathStep) string {
	var b strings.Builder
	for _, s := range steps {
		switch {
		case s.isIndex:
			fmt.Fprintf(&b, "[%d]", s.index)
		case b.Len() > 0 && !hclsyntax.ValidIdentifier(s.name):
			b.WriteString("[" + string(hclwrite.TokensForValue(cty.StringVal(s.name)).Bytes()) + "]")
		case b.Len() > 0:
			b.WriteString("." + s.name)
		default:
			b.WriteString(s.name)
		}
	}
	return b.String()
}

// inputText writes the input t traced to, such as var.policies["ReadOnly"].
func inputText(t traced) string {
	s := "var." + t.variable
	if sub := pathText(slices.Concat([]pathStep{{name: "x"}}, t.sub)); len(sub) > 1 {
		s += sub[1:]
	}
	return s
}

// instance follows the path into the argument of a call that makes
// several instances, for the instance key: through each.value, into the
// item at the key of the call's for_each; or into the element at the
// call's count index or for_each key of what the argument indexes, such
// as local.queues[count.index].settings. What it goes into is a list or
// an object literal (see callLiteral).
func (w *driftWalk) instance(block *hclsyntax.Block, key instanceKey) codeSource {
	name := w.steps[0].name
	attr, ok := block.Body.Attributes[name]
	if !ok {
		return w.manual(sourceModule, block.DefRange(), "the call makes several instances, and doesn't set "+name+" for them: edit it by hand")
	}
	w.attrAt = 1
	lit, ok := w.instanceValue(block, attr.Expr, key)
	if !ok {
		return w.manual(sourceModule, attr.Expr.Range(), "the call makes several instances, and "+name+" isn't each one's own literal: edit it by hand")
	}
	w.file, w.f = lit.file, lit.f
	w.steps = slices.Concat(w.steps[:1], lit.into, w.steps[1:])
	w.mod.offset += len(lit.into)
	w.mod.each = len(lit.into)
	return w.expr(lit.expr, holder{}, []string{name}, 1)
}

// instanceLiteral is a literal of a call's argument: expr, in file, and
// the steps into it that the argument's value is at.
type instanceLiteral struct {
	expr hclsyntax.Expression
	into []pathStep
	file string
	f    *hclfile.File
}

// instanceValue returns where e, the argument of block, a call that makes
// several instances, has the instance key's own value (see instance).
func (w *driftWalk) instanceValue(block *hclsyntax.Block, e hclsyntax.Expression, key instanceKey) (instanceLiteral, bool) {
	switch x := e.(type) {
	case *hclsyntax.ParenthesesExpr:
		return w.instanceValue(block, x.Expression, key)
	case *hclsyntax.ScopeTraversalExpr:
		forEach, set := block.Body.Attributes["for_each"]
		if x.Traversal.RootName() != "each" || len(x.Traversal) < 2 || !set || !key.hasKey {
			return instanceLiteral{}, false
		}
		if step, ok := x.Traversal[1].(hcl.TraverseAttr); !ok || step.Name != "value" {
			return instanceLiteral{}, false
		}
		into, ok := traversalSteps(x.Traversal[2:])
		if !ok {
			return instanceLiteral{}, false
		}
		lit, ok := w.callLiteral(block, forEach.Expr)
		obj, isObj := lit.expr.(*hclsyntax.ObjectConsExpr)
		if !ok || !isObj {
			return instanceLiteral{}, false
		}
		lit.expr, lit.into = objectItem(obj, key.key), into
		return lit, lit.expr != nil
	case *hclsyntax.IndexExpr:
		lit, ok := w.callLiteral(block, x.Collection)
		if !ok {
			return instanceLiteral{}, false
		}
		lit.expr = instanceElement(lit.expr, x.Key, key)
		return lit, lit.expr != nil
	case *hclsyntax.RelativeTraversalExpr:
		lit, ok := w.instanceValue(block, x.Source, key)
		into, valid := traversalSteps(x.Traversal)
		if !ok || !valid {
			return instanceLiteral{}, false
		}
		lit.into = slices.Concat(lit.into, into)
		return lit, true
	}
	return instanceLiteral{}, false
}

// callLiteral returns the list or object literal e, an expression of the
// call block, is: written in the call; the value of a local; or, in a
// root environments share, the value the environment's var file gives a
// variable. A local or a variable is followed only where nothing outside
// the call refers to it, as an edit of it reaches only the call then.
func (w *driftWalk) callLiteral(block *hclsyntax.Block, e hclsyntax.Expression) (instanceLiteral, bool) {
	lit := instanceLiteral{expr: e, file: w.file, f: w.f}
	if x, ok := e.(*hclsyntax.ScopeTraversalExpr); ok && len(x.Traversal) == 2 {
		step, _ := x.Traversal[1].(hcl.TraverseAttr)
		root, name := x.Traversal.RootName(), step.Name
		switch {
		case name == "":
		case root == "local":
			def, ok := w.cfg.locals[name]
			if !ok || w.cfg.uses[name] > blockUses(block, root, name) {
				return instanceLiteral{}, false
			}
			lit = instanceLiteral{expr: def.attr.Expr, file: def.file, f: def.f}
		case root == "var" && w.e.env != "":
			v := w.cfg.variables[name]
			val, ok := w.envValue(name)
			if v == nil || sensitiveVariable(v) || !ok || w.cfg.varUses[name] > blockUses(block, root, name) {
				return instanceLiteral{}, false
			}
			lit = instanceLiteral{expr: val.Attr.Expr, file: val.Path, f: val.File}
		}
	}
	switch lit.expr.(type) {
	case *hclsyntax.ObjectConsExpr, *hclsyntax.TupleConsExpr:
		return lit, true
	}
	return instanceLiteral{}, false
}

// blockUses counts the references in block to root.name, such as
// local.queues.
func blockUses(block *hclsyntax.Block, root, name string) int {
	n := 0
	for _, t := range hclfile.Traversals(block.Body) {
		if t.RootName() != root || len(t) < 2 {
			continue
		}
		if step, ok := t[1].(hcl.TraverseAttr); ok && step.Name == name {
			n++
		}
	}
	return n
}

// objectItem returns the value of obj's item at key, or nil.
func objectItem(obj *hclsyntax.ObjectConsExpr, key string) hclsyntax.Expression {
	for _, item := range obj.Items {
		if hclfile.KeyName(item.KeyExpr) == key {
			return item.ValueExpr
		}
	}
	return nil
}

// instanceElement returns, of collection, a list literal index is
// count.index into or an object literal it is each.key into, the element
// of the instance key key, or nil.
func instanceElement(collection, index hclsyntax.Expression, key instanceKey) hclsyntax.Expression {
	ref, ok := index.(*hclsyntax.ScopeTraversalExpr)
	if !ok || len(ref.Traversal) != 2 {
		return nil
	}
	step, ok := ref.Traversal[1].(hcl.TraverseAttr)
	if !ok {
		return nil
	}
	switch c := collection.(type) {
	case *hclsyntax.TupleConsExpr:
		if ref.Traversal.RootName() == "count" && step.Name == "index" && key.isNum && key.index < len(c.Exprs) {
			return c.Exprs[key.index]
		}
	case *hclsyntax.ObjectConsExpr:
		if ref.Traversal.RootName() == "each" && step.Name == "key" && key.hasKey {
			return objectItem(c, key.key)
		}
	}
	return nil
}

// typeAt is driftWalk.typeAt for a call's argument: the module's
// variable's type, into the steps up to n, else the resource's attribute's
// type there.
func (cw *callWalk) typeAt(w *driftWalk, n int) cty.Type {
	if ty, ok := cw.module.variables[w.steps[0].name]; ok && n >= 1+cw.each {
		if t := descendType(ty, w.steps[1+cw.each:n]); t != cty.NilType && !t.HasDynamicTypes() {
			return t
		}
	}
	if n < cw.offset {
		return cty.NilType
	}
	return resourceTypeAt(w.e.schemas, w.c.Type, slices.Concat(cw.prefix, w.steps[cw.offset:n]))
}

// fits reports whether value, a map of the attributes a call's argument
// left out is to be set to, is all the module's variable needs: unless
// its type is an object with other attributes that aren't optional.
func (cw *callWalk) fits(variable string, value any) bool {
	ty, ok := cw.module.variables[variable]
	if !ok || !ty.IsObjectType() {
		return true
	}
	m, _ := value.(map[string]any)
	for name := range ty.AttributeTypes() {
		if _, set := m[name]; !set && !ty.AttributeOptional(name) {
			return false
		}
	}
	return true
}

// nullDefault reports whether the module's variable has null for its
// default, so that a call that leaves it out gets none, as one that sets
// it to null does. Where it has another default, or none, a note says the
// call sets it to null all the same; where the module's code doesn't
// say, there is no note.
func (cw *callWalk) nullDefault(variable string) (bool, string) {
	v := cw.module.cfg.variables[variable]
	if v == nil {
		return false, ""
	}
	attr, ok := v.Body.Attributes["default"]
	if !ok {
		return false, fmt.Sprintf("set to null, as the module %s has no default for var.%s", cw.module.dir, variable)
	}
	value, diags := attr.Expr.Value(nil)
	switch {
	case diags.HasErrors():
		return false, ""
	case value.IsNull():
		return true, ""
	}
	return false, fmt.Sprintf("set to null, as the default of var.%s in the module %s differs from the cloud's value", variable, cw.module.dir)
}

// resourceTypeAt returns the type of what steps go to in a resource of
// typ: through its nested blocks, to an argument, then into its value;
// cty.NilType if the schemas don't say.
func resourceTypeAt(schemas *tfjson.ProviderSchemas, typ string, steps []pathStep) cty.Type {
	var names []string
	for i, s := range steps {
		if s.isIndex {
			continue
		}
		names = append(names, s.name)
		if schemaBlockType(schemas, typ, names) {
			continue
		}
		return descendType(tfrun.AttributeType(schemas, typ, names), steps[i+1:])
	}
	return cty.NilType
}

// descendType returns the type of what steps go to in a value of ty, or
// cty.NilType if ty doesn't have it.
func descendType(ty cty.Type, steps []pathStep) cty.Type {
	for _, s := range steps {
		switch {
		case ty == cty.NilType:
			return ty
		case s.isIndex && (ty.IsListType() || ty.IsSetType()):
			ty = ty.ElementType()
		case s.isIndex && ty.IsTupleType() && s.index < len(ty.TupleElementTypes()):
			ty = ty.TupleElementTypes()[s.index]
		case !s.isIndex && ty.IsMapType():
			ty = ty.ElementType()
		case !s.isIndex && ty.IsObjectType() && ty.HasAttribute(s.name):
			ty = ty.AttributeType(s.name)
		default:
			return cty.NilType
		}
	}
	return ty
}

// otherArgumentWithKey returns the name of an argument of the call block,
// but for skip, that is an object literal with the key c's attribute ends
// in, where c is a key removed in the cloud; "" if there is none.
func otherArgumentWithKey(block *hclsyntax.Block, skip string, steps []pathStep, c *Change) string {
	if c.value != nil || c.Kind != Changed || len(steps) < 2 || steps[len(steps)-1].isIndex {
		return ""
	}
	key := steps[len(steps)-1].name
	for _, name := range slices.Sorted(maps.Keys(block.Body.Attributes)) {
		obj, ok := block.Body.Attributes[name].Expr.(*hclsyntax.ObjectConsExpr)
		if !ok || name == skip {
			continue
		}
		for _, item := range obj.Items {
			if hclfile.KeyName(item.KeyExpr) == key {
				return name
			}
		}
	}
	return ""
}
