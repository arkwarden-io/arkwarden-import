// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	"fmt"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
)

// refactorAddress is the address a moved or removed block names, as in
// module.vpc.aws_subnet.a[0]: the module calls it is in, without their
// instance keys, and the resource's type and label, both empty for a
// module call.
type refactorAddress struct {
	text       string
	modules    []string
	typ, label string
	// keyed says the address names an instance, as aws_subnet.a[0].
	keyed bool
}

// resource returns the resource or module call a names, without instance
// keys, as module.vpc.aws_subnet.a or module.vpc.
func (a refactorAddress) resource() string {
	parts := append([]string(nil), a.modules...)
	if a.typ != "" {
		parts = append(parts, a.typ+"."+a.label)
	}
	return strings.Join(parts, ".")
}

// parseRefactorAddress returns the address attr, the from or to of a moved
// or removed block in src, names; false if it names none.
func parseRefactorAddress(attr *hclsyntax.Attribute, src []byte) (refactorAddress, bool) {
	traversal, diags := hcl.AbsTraversalForExpr(attr.Expr)
	if diags.HasErrors() {
		return refactorAddress{}, false
	}
	a := refactorAddress{text: strings.TrimSpace(string(attr.Expr.Range().SliceBytes(src)))}
	var names []string
	for i, step := range traversal {
		switch s := step.(type) {
		case hcl.TraverseRoot:
			names = append(names, s.Name)
		case hcl.TraverseAttr:
			names = append(names, s.Name)
		case hcl.TraverseIndex:
			if i == len(traversal)-1 {
				a.keyed = true
			}
		default:
			return refactorAddress{}, false
		}
	}
	for len(names) >= 2 && names[0] == "module" {
		a.modules = append(a.modules, "module."+names[1])
		names = names[2:]
	}
	switch len(names) {
	case 0:
		return a, len(a.modules) > 0
	case 2:
		a.typ, a.label = names[0], names[1]
		return a, true
	}
	return refactorAddress{}, false
}

// MovesCheck checks the moved and removed blocks of the root in dir: each
// moved block moves a resource to one the root declares, or into a
// module call it makes, or to one a removed block then forgets, and keeps
// its type; no moved or removed block starts from what the root still
// declares, and a removed block names no instance; and the moves together
// move each resource once, with no cycle and no two onto one address (see
// rootfile.ConflictingMoves).
func MovesCheck(dir string) (Check, error) {
	files, err := hclfile.ConfigFiles(dir)
	m := &movesChecker{dir: dir, check: Check{Name: CheckMoves, Passed: true}, declared: map[string]bool{}, removed: map[string]bool{}}
	if err != nil {
		return m.check, err
	}
	m.collectDeclared(files)
	m.collectRemoved(files)
	for _, f := range files {
		for _, b := range f.Syntax.Blocks {
			if b.Type == "moved" || b.Type == "removed" {
				m.block(f, b)
			}
		}
	}
	if problem := rootfile.ConflictingMoves(m.moved, nil); problem != "" {
		m.fail("%s", problem)
	}
	return m.check, nil
}

// movesChecker is what MovesCheck reads the root with: what it declares,
// what its removed blocks take, and the moves found so far.
type movesChecker struct {
	dir      string
	check    Check
	declared map[string]bool
	// removed is what the removed blocks take, which a moved block may
	// move a resource to first, as one instance or one resource of a
	// module call that keeps others (see Removal.Instance and
	// Retype.Removed).
	removed map[string]bool
	moved   []rootfile.Move
}

// fail fails the check, with a detail.
func (m *movesChecker) fail(format string, args ...any) {
	m.check.Passed = false
	m.check.Details = append(m.check.Details, fmt.Sprintf(format, args...))
}

// collectDeclared records the resources and module calls the root
// declares.
func (m *movesChecker) collectDeclared(files []*hclfile.File) {
	for _, f := range files {
		for _, b := range f.Syntax.Blocks {
			switch {
			case b.Type == "resource" && len(b.Labels) == 2:
				m.declared[b.Labels[0]+"."+b.Labels[1]] = true
			case b.Type == "module" && len(b.Labels) == 1:
				m.declared["module."+b.Labels[0]] = true
			}
		}
	}
}

// collectRemoved records what the removed blocks take.
func (m *movesChecker) collectRemoved(files []*hclfile.File) {
	for _, f := range files {
		for _, b := range f.Syntax.Blocks {
			if attr, ok := b.Body.Attributes["from"]; ok && b.Type == "removed" {
				if from, ok := parseRefactorAddress(attr, f.Src); ok {
					m.removed[from.text] = true
				}
			}
		}
	}
}

// declares reports whether the root declares what a names: the
// resource, or the module call a is in or is.
func (m *movesChecker) declares(a refactorAddress) bool {
	if len(a.modules) > 0 {
		return m.declared[a.modules[0]]
	}
	return m.declared[a.typ+"."+a.label]
}

// stillDeclared reports whether the root declares what a, the from of
// a moved or removed block, names: a resource of the root, or a module
// call. Of a resource in a module call the root still makes, only the
// module can tell.
func (m *movesChecker) stillDeclared(a refactorAddress) bool {
	switch {
	case len(a.modules) == 0:
		return m.declared[a.typ+"."+a.label]
	case len(a.modules) == 1 && a.typ == "":
		return m.declared[a.modules[0]]
	}
	return false
}

// block checks the moved or removed block b of the file f.
func (m *movesChecker) block(f *hclfile.File, b *hclsyntax.Block) {
	where := fmt.Sprintf("%s:%d", rel(m.dir, f.Path), b.DefRange().Start.Line)
	fromAttr, ok := b.Body.Attributes["from"]
	if !ok {
		m.fail("%s: %s block has no from", where, b.Type)
		return
	}
	from, ok := parseRefactorAddress(fromAttr, f.Src)
	if !ok {
		m.fail("%s: %s block's from isn't an address", where, b.Type)
		return
	}
	if b.Type == "removed" {
		switch {
		case from.keyed:
			m.fail("%s: removed block from %s names an instance; it takes the whole resource or module call", where, from.text)
		case m.stillDeclared(from):
			m.fail("%s: removed block from %s, which the root still declares", where, from.text)
		}
		return
	}
	toAttr, ok := b.Body.Attributes["to"]
	if !ok {
		m.fail("%s: moved block has no to", where)
		return
	}
	to, ok := parseRefactorAddress(toAttr, f.Src)
	if !ok {
		m.fail("%s: moved block's to isn't an address", where)
		return
	}
	m.checkMove(where, from, to)
	m.moved = append(m.moved, rootfile.Move{From: from.text, To: to.text})
}

// checkMove checks the moved block at where, from one address to
// another.
func (m *movesChecker) checkMove(where string, from, to refactorAddress) {
	if !m.declares(to) && (to.keyed || !m.removed[to.text]) {
		m.fail("%s: moved block to %s, which the root doesn't declare, and no removed block takes", where, to.text)
	}
	// Within one resource or module call, a moved block only changes
	// instance keys, as from aws_subnet.a to aws_subnet.a[0]. An
	// instance may leave a resource the root still declares, as
	// aws_subnet.a["x"] to aws_subnet.departed_a_x, if the resource
	// no longer has its key, which only the plan can tell.
	if from.resource() != to.resource() && !from.keyed && m.stillDeclared(from) {
		m.fail("%s: moved block from %s, which the root still declares", where, from.text)
	}
	switch {
	case from.typ == to.typ:
	case from.typ == "" || to.typ == "":
		m.fail("%s: moved block from %s to %s moves between a module call and a resource", where, from.text, to.text)
	default:
		m.fail("%s: moved block from %s to %s changes the resource type", where, from.text, to.text)
	}
}
