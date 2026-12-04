// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

// Package fold rewrites groups of similar resources, ones whose blocks
// differ only in literal values, into one resource that has a for_each, as a
// person writes them, with the moved blocks that make state follow and the
// references and import blocks rewritten to the new addresses. It reads and
// writes configuration files only: it knows no provider and runs no
// Terraform, so the engine and anything else that has a directory of .tf
// files can call it (see Files and Dir).
//
// A group is folded only where that is clearly safe: three or more
// resources of one type, in one file, whose arguments and nested blocks are
// the same but for literal values at the same places, whatever else they
// hold being written the same. What can't be shown the same stays as it is,
// and the report says why (see Result.Notes).
package fold

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/fsutil"
)

// DefaultMinimum is how many resources make a group.
const DefaultMinimum = 3

// DefaultLocalsFile is the file the locals go in, where arkwarden-import keeps
// its own.
const DefaultLocalsFile = "locals.tf"

// DefaultMovesFile is the file the moved blocks go in, where arkwarden-import keeps its own.
const DefaultMovesFile = "moves.tf"

// Options say what to fold.
type Options struct {
	// Minimum is how few resources of one type make a group; DefaultMinimum
	// if 0.
	Minimum int
	// Partition, if set, tells by resource address, such as aws_sqs_queue.a,
	// which part of the root the resource is in, for the resources of
	// different parts never to fold together; those it has no entry for are
	// in the part of their file. The engine uses it for the file each
	// resource is to be split into.
	Partition map[string]string
	// NoMoves leaves out the moved blocks: the caller moves what is in
	// state to the new addresses itself, as the engine does for the roots it
	// generates again, and the import blocks of the files follow the
	// resources, as they always do. Without it, every resource folded has a
	// moved block, which is harmless where there is no state.
	NoMoves bool
	// LocalsFile is the file the locals that hold what each key of a for_each
	// sets go in, appended to if the files have one; DefaultLocalsFile if
	// empty.
	LocalsFile string
	// MovesFile is the file the moved blocks go in, appended to if the
	// files have one; DefaultMovesFile if empty.
	MovesFile string
	// Skip are the addresses of resources, such as aws_sqs_queue.a, to leave
	// as they are, with why, which the report gives: the engine leaves out
	// those a plan blames.
	Skip map[string]string
	// Only, if not empty, are the addresses of the groups to fold, such as
	// aws_sqs_queue.sqs_queues, as Group.Address gives them; the others stay
	// as they are. The groups are settled, and named, for all the files
	// first, so that an address means the same with or without Only; one
	// that is no group is an error.
	Only []string
}

// Group is a set of resources folded into one.
type Group struct {
	// Type is the resource type, Name the label of the resource that has
	// the for_each, and File the file it is in.
	Type, Name, File string
	// Keys are the keys of the for_each, the labels the resources had, in
	// order.
	Keys []string
	// Fields are what each key sets, the values that differ, in order;
	// none where the keys are all there is.
	Fields []string
}

// Address is where the folded resource is.
func (g Group) Address() string {
	return g.Type + "." + g.Name
}

// Move is a moved block: what was at From is at To.
type Move struct {
	From, To string
}

// Result is what folding made of the files.
type Result struct {
	// Files are the files that changed, by name, with their new content,
	// and the file of moved blocks if it is new.
	Files map[string][]byte
	// Groups are the resources folded, sorted by address.
	Groups []Group
	// Moves are the moved blocks, sorted by where they move to.
	Moves []Move
	// Notes say what stays as it is although it could be thought to fold,
	// with why, sorted.
	Notes []string
}

// Summary lists, one line each, what Result folded: the report's lines.
func (r *Result) Summary() []string {
	lines := make([]string, 0, len(r.Groups))
	for _, g := range r.Groups {
		lines = append(lines, fmt.Sprintf("%s: %d %s resources are now one with a for_each, %s", g.Address(), len(g.Keys), g.Type, quoteKeys(g.Keys)))
	}
	return lines
}

func quoteKeys(keys []string) string {
	const shown = 6
	quoted := make([]string, 0, shown+1)
	for i, k := range keys {
		if i == shown {
			quoted = append(quoted, fmt.Sprintf("and %d more", len(keys)-shown))
			break
		}
		quoted = append(quoted, fmt.Sprintf("%q", k))
	}
	return strings.Join(quoted, ", ")
}

// Write writes the changed files into dir.
func (r *Result) Write(dir string) error {
	names := make([]string, 0, len(r.Files))
	for name := range r.Files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		if err := fsutil.WriteFile(filepath.Join(dir, name), r.Files[name], 0o644); err != nil {
			return err
		}
	}
	return nil
}

// Dir folds the .tf files of dir, and returns what changed without writing
// it (see Result.Write).
func Dir(dir string, opts Options) (*Result, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.tf"))
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	for _, path := range paths {
		info, err := os.Stat(path)
		if err != nil {
			return nil, err
		}
		if info.IsDir() {
			continue
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		files[filepath.Base(path)] = content
	}
	return Files(files, opts)
}

// parsed is a configuration file read.
type parsed struct {
	name string
	src  []byte
	body *hclsyntax.Body
}

// resource is a resource block, and what is known of folding it.
type resource struct {
	file       *parsed
	block      *hclsyntax.Block
	typ, label string
	// partition says which part of the root the resource is in.
	partition string
	// why, if set, is why the resource stays as it is.
	why string
	// items are the top-level arguments and blocks of the resource, each
	// with the skeleton that says what it is but for its literal values.
	items  []item
	leaves []leaf
}

func (r *resource) address() string { return r.typ + "." + r.label }

// skeleton is the resource's body with its literal values taken out: what
// resources must share to fold.
func (r *resource) skeleton() string {
	var b strings.Builder
	for _, it := range r.items {
		b.WriteString(it.skeleton)
		b.WriteByte('\n')
	}
	return b.String()
}

// Files folds the configuration in files, the content of .tf files by name,
// and returns what changed. It fails only on a file that doesn't parse.
func Files(files map[string][]byte, opts Options) (*Result, error) {
	if opts.Minimum <= 0 {
		opts.Minimum = DefaultMinimum
	}
	if opts.LocalsFile == "" {
		opts.LocalsFile = DefaultLocalsFile
	}
	if opts.MovesFile == "" {
		opts.MovesFile = DefaultMovesFile
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	var configs []*parsed
	for _, name := range names {
		f, diags := hclsyntax.ParseConfig(files[name], name, hcl.InitialPos)
		if diags.HasErrors() {
			return nil, fmt.Errorf("parse %s: %w", name, diags)
		}
		configs = append(configs, &parsed{name: name, src: files[name], body: f.Body.(*hclsyntax.Body)})
	}
	sensitive := sensitiveVariables(configs)
	var all []*resource
	labels := map[string]bool{}
	for _, c := range configs {
		for _, b := range c.body.Blocks {
			if b.Type != "resource" || len(b.Labels) != 2 {
				continue
			}
			r := &resource{file: c, block: b, typ: b.Labels[0], label: b.Labels[1]}
			r.partition = c.name
			if p, ok := opts.Partition[r.address()]; ok {
				r.partition = p
			}
			labels[r.address()] = true
			r.read(sensitive)
			if why := opts.Skip[r.address()]; why != "" {
				r.why = why
			}
			all = append(all, r)
		}
	}
	for _, c := range configs {
		for _, b := range c.body.Blocks {
			if b.Type == "locals" {
				for name := range b.Body.Attributes {
					labels["local."+name] = true
				}
			}
		}
	}
	plan := formGroups(all, labels, opts)
	if len(opts.Only) > 0 {
		var err error
		if plan.folds, err = only(plan.folds, opts.Only); err != nil {
			return nil, err
		}
	}
	if len(plan.folds) == 0 {
		return &Result{Notes: plan.notes}, nil
	}
	return plan.rewrite(configs, opts)
}

// sensitiveVariables returns the names of the variables the configuration
// declares sensitive.
func sensitiveVariables(configs []*parsed) map[string]bool {
	out := map[string]bool{}
	for _, c := range configs {
		for _, b := range c.body.Blocks {
			if b.Type != "variable" || len(b.Labels) != 1 {
				continue
			}
			if attr, ok := b.Body.Attributes["sensitive"]; ok {
				if v, diags := attr.Expr.Value(nil); !diags.HasErrors() && v.Type() == cty.Bool && v.IsKnown() && !v.IsNull() && v.True() {
					out[b.Labels[0]] = true
				}
			}
		}
	}
	return out
}

// secretish are the names of arguments that hold, or may hold, a secret.
var secretish = regexp.MustCompile(`(?i)password|passwd|secret_string|secret_key|secret_value|client_secret|token|private_key|api_key|access_key|credential|connection_string|shared_key|_wo(_version)?$`)

// read says what the resource is, or why it stays as it is.
func (r *resource) read(sensitive map[string]bool) {
	body := r.block.Body
	for _, meta := range []string{"count", "for_each", "depends_on"} {
		if _, ok := body.Attributes[meta]; ok {
			r.why = "it sets " + meta
			return
		}
	}
	for _, b := range body.Blocks {
		switch b.Type {
		case "lifecycle", "provisioner", "connection":
			r.why = "it has a " + b.Type + " block"
			return
		}
	}
	for _, t := range traversals(body) {
		if t.RootName() == "var" && len(t) > 1 {
			if attr, ok := t[1].(hcl.TraverseAttr); ok && sensitive[attr.Name] {
				r.why = "it reads the sensitive variable " + attr.Name
				return
			}
		}
	}
	w := &walker{src: r.file.src}
	if w.sensitiveCall(body) {
		r.why = "it calls sensitive()"
		return
	}
	w.walkTop(body)
	if w.secret != "" {
		r.why = "its argument " + w.secret + " may hold a secret"
		return
	}
	r.items, r.leaves = w.items, w.leaves
}

// traversals returns every traversal the expressions under body hold.
func traversals(body *hclsyntax.Body) []hcl.Traversal {
	var out []hcl.Traversal
	_ = hclsyntax.VisitAll(body, func(n hclsyntax.Node) hcl.Diagnostics {
		if e, ok := n.(*hclsyntax.ScopeTraversalExpr); ok {
			out = append(out, e.Traversal)
		}
		return nil
	})
	return out
}

// plural returns the plural of the last word of name.
func plural(name string) string {
	switch {
	case strings.HasSuffix(name, "s"), strings.HasSuffix(name, "x"), strings.HasSuffix(name, "ch"), strings.HasSuffix(name, "sh"):
		return name + "es"
	case len(name) > 1 && strings.HasSuffix(name, "y") && !strings.ContainsRune("aeiou", rune(name[len(name)-2])):
		return name[:len(name)-1] + "ies"
	}
	return name + "s"
}

// groupName returns the label of the resource that has the for_each of a
// group of typ: what the type is, in plural, without the provider's prefix.
func groupName(typ string, taken map[string]bool) string {
	short := typ
	if _, rest, ok := strings.Cut(typ, "_"); ok && rest != "" {
		short = rest
	}
	base := plural(short)
	name := base
	for n := 2; taken[typ+"."+name]; n++ {
		name = fmt.Sprintf("%s_%d", base, n)
	}
	taken[typ+"."+name] = true
	return name
}

// plans is what formGroups settled on.
type plans struct {
	folds []*fold
	notes []string
}

// fold is a group of resources and the one that has the for_each.
type fold struct {
	group   Group
	members []*resource
	// local is the name of the local that holds what each key sets.
	local string
	// fields are the values that differ, by leaf index: where the leaf is
	// replaced by what, and what the map of each key has.
	fields []field
	// keyed are the leaves each.key replaces, and none of the map has.
	keyed map[int]bool
}

// field is a value that differs between the resources of a fold.
type field struct {
	name string
	// leaves are the leaves, by index, that read it: all of the same value
	// for every resource.
	leaves []int
}

// formGroups settles what folds: the resources of each type and part with
// the same skeleton, as many as Options.Minimum asks for.
func formGroups(all []*resource, labels map[string]bool, opts Options) plans {
	type classKey struct{ typ, partition string }
	byClass := map[classKey][]*resource{}
	var order []classKey
	for _, r := range all {
		k := classKey{r.typ, r.partition}
		if _, ok := byClass[k]; !ok {
			order = append(order, k)
		}
		byClass[k] = append(byClass[k], r)
	}
	sort.Slice(order, func(i, j int) bool {
		if order[i].typ != order[j].typ {
			return order[i].typ < order[j].typ
		}
		return order[i].partition < order[j].partition
	})
	var p plans
	taken := map[string]bool{}
	for a := range labels {
		taken[a] = true
	}
	for _, k := range order {
		rs := byClass[k]
		if len(rs) < opts.Minimum {
			continue
		}
		slices.SortFunc(rs, func(a, b *resource) int { return strings.Compare(a.label, b.label) })
		p.group(rs, taken, opts, k.typ)
	}
	sort.Strings(p.notes)
	return p
}

// group settles what folds of rs, the resources of one type in one part.
func (p *plans) group(rs []*resource, taken map[string]bool, opts Options, typ string) {
	skipped := map[string][]string{}
	bySkeleton := map[string][]*resource{}
	var skeletons []string
	for _, r := range rs {
		if r.why != "" {
			skipped[r.why] = append(skipped[r.why], r.label)
			continue
		}
		s := r.skeleton()
		if _, ok := bySkeleton[s]; !ok {
			skeletons = append(skeletons, s)
		}
		bySkeleton[s] = append(bySkeleton[s], r)
	}
	for why, labels := range skipped {
		p.notes = append(p.notes, stays(typ, labels, why))
	}
	sort.SliceStable(skeletons, func(i, j int) bool { return bySkeleton[skeletons[i]][0].label < bySkeleton[skeletons[j]][0].label })
	var reference *resource
	var left []*resource
	var eligible int
	for _, s := range skeletons {
		members := bySkeleton[s]
		eligible += len(members)
		if reference == nil || len(members) > len(bySkeleton[reference.skeleton()]) {
			reference = members[0]
		}
		if len(members) < opts.Minimum {
			left = append(left, members...)
			continue
		}
		f, why := plan(members, taken, typ)
		if why != "" {
			p.notes = append(p.notes, stays(typ, labelsOf(members), why))
			continue
		}
		p.folds = append(p.folds, f)
	}
	if eligible >= opts.Minimum && len(left) > 0 && reference != nil {
		for _, r := range left {
			p.notes = append(p.notes, fmt.Sprintf("%s.%s stays as it is, its blocks differ from the others of the type in more than literal values: %s", typ, r.label, differing(reference, r)))
		}
	}
}

func labelsOf(rs []*resource) []string {
	out := make([]string, len(rs))
	for i, r := range rs {
		out[i] = r.label
	}
	return out
}

// listLabels lists labels, as many as a note has room for.
func listLabels(labels []string) string {
	slices.Sort(labels)
	if len(labels) > 5 {
		return strings.Join(labels[:5], ", ") + fmt.Sprintf(" and %d more", len(labels)-5)
	}
	return strings.Join(labels, ", ")
}

// differing names the arguments and blocks of b that aren't written as a's
// are, where they differ in more than literal values.
func differing(a, b *resource) string {
	have := map[string]string{}
	for _, it := range a.items {
		have[it.name] = it.skeleton
	}
	var names []string
	seen := map[string]bool{}
	for _, it := range b.items {
		if have[it.name] != it.skeleton && !seen[it.name] {
			names = append(names, it.name)
			seen[it.name] = true
		}
		delete(have, it.name)
	}
	for name := range have {
		if !seen[name] {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	if len(names) == 0 {
		return "the order of its blocks"
	}
	return strings.Join(names, ", ")
}

// plan settles one fold of members, which share a skeleton, or says why
// they don't fold.
func plan(members []*resource, taken map[string]bool, typ string) (*fold, string) {
	labels := map[string]bool{}
	for _, m := range members {
		labels[m.label] = true
	}
	for _, m := range members {
		for _, t := range traversals(m.block.Body) {
			if t.RootName() != typ || len(t) < 2 {
				continue
			}
			if attr, ok := t[1].(hcl.TraverseAttr); ok && labels[attr.Name] {
				return nil, "they refer to each other"
			}
		}
	}
	n := len(members[0].leaves)
	varying := make([]int, 0, n)
	for i := 0; i < n; i++ {
		for _, m := range members[1:] {
			if !members[0].leaves[i].val.RawEquals(m.leaves[i].val) {
				varying = append(varying, i)
				break
			}
		}
	}
	if len(varying) == 0 {
		return nil, "nothing differs between them"
	}
	f := &fold{members: members, keyed: map[int]bool{}}
	f.group = Group{Type: typ, File: members[0].file.name}
	for _, m := range members {
		f.group.Keys = append(f.group.Keys, m.label)
	}
	usedFields := map[string]bool{}
	byValues := map[string]int{}
	for _, i := range varying {
		keyed := true
		var sig strings.Builder
		for _, m := range members {
			v := m.leaves[i].val
			if v.Type() != cty.String || v.AsString() != m.label {
				keyed = false
			}
			fmt.Fprintf(&sig, "%s\x00", valueText(v))
		}
		if keyed {
			f.keyed[i] = true
			continue
		}
		last := strings.ToLower(members[0].leaves[i].path[len(members[0].leaves[i].path)-1])
		sig.WriteString("\x01" + last)
		if at, ok := byValues[sig.String()]; ok {
			f.fields[at].leaves = append(f.fields[at].leaves, i)
			continue
		}
		name := fieldName(members[0].leaves[i].path)
		base := name
		for n := 2; usedFields[name]; n++ {
			name = fmt.Sprintf("%s_%d", base, n)
		}
		usedFields[name] = true
		byValues[sig.String()] = len(f.fields)
		f.fields = append(f.fields, field{name: name, leaves: []int{i}})
	}
	for _, fl := range f.fields {
		f.group.Fields = append(f.group.Fields, fl.name)
	}
	f.group.Name = groupName(typ, taken)
	f.local = f.group.Name
	for n := 2; taken["local."+f.local]; n++ {
		f.local = fmt.Sprintf("%s_%d", f.group.Name, n)
	}
	taken["local."+f.local] = true
	return f, ""
}

// valueText renders a value for comparing and for the map of a fold.
func valueText(v cty.Value) string {
	return string(hclwrite.TokensForValue(v).Bytes())
}

var nonName = regexp.MustCompile(`[^a-z0-9]+`)

// fieldName makes a name for the argument at path: the names of what holds
// it, lower case, joined with underscores.
func fieldName(path []string) string {
	name := strings.Trim(nonName.ReplaceAllString(strings.ToLower(strings.Join(path, "_")), "_"), "_")
	if name == "" {
		return "value"
	}
	if name[0] >= '0' && name[0] <= '9' {
		return "v_" + name
	}
	return name
}

// edit replaces a range of a file's bytes.
type edit struct {
	start, end int
	text       string
}

// rewrite makes the edits of the folds, and the references and imports to
// the resources they fold, on files.
func (p plans) rewrite(configs []*parsed, opts Options) (*Result, error) {
	type key struct{ typ, label string }
	to := map[key]string{}
	removed := map[*parsed][]edit{}
	edits := map[*parsed][]edit{}
	res := &Result{Notes: p.notes, Files: map[string][]byte{}}
	var localBlocks []string
	for _, f := range p.folds {
		sort.Slice(f.members, func(i, j int) bool {
			return f.members[i].block.TypeRange.Start.Byte < f.members[j].block.TypeRange.Start.Byte
		})
		first := f.members[0]
		// The block that stays, first in the file, is the one the others
		// become: the keys are sorted, wherever the blocks are.
		slices.Sort(f.group.Keys)
		for _, m := range f.members {
			to[key{f.group.Type, m.label}] = fmt.Sprintf("%s.%s[%q]", f.group.Type, f.group.Name, m.label)
			res.Moves = append(res.Moves, Move{From: m.address(), To: to[key{f.group.Type, m.label}]})
		}
		edits[first.file] = append(edits[first.file], f.edits(first)...)
		if len(f.fields) > 0 {
			localBlocks = append(localBlocks, f.locals())
		}
		for _, m := range f.members[1:] {
			removed[m.file] = append(removed[m.file], deletion(m))
		}
		res.Groups = append(res.Groups, f.group)
	}
	sort.Slice(res.Groups, func(i, j int) bool { return res.Groups[i].Address() < res.Groups[j].Address() })
	sort.Slice(res.Moves, func(i, j int) bool { return res.Moves[i].To < res.Moves[j].To })
	changed := map[string][]byte{}
	for _, c := range configs {
		edits[c] = append(edits[c], references(c, func(typ, label string) (string, bool) {
			s, ok := to[key{typ, label}]
			return s, ok
		}, removed[c])...)
		all := append(slices.Clone(edits[c]), removed[c]...)
		if len(all) == 0 {
			continue
		}
		out, err := apply(c, all)
		if err != nil {
			return nil, err
		}
		if string(out) != string(c.src) {
			changed[c.name] = out
		}
	}
	copyFiles(res.Files, changed)
	if err := res.appendBlocks(configs, opts.LocalsFile, localBlocks); err != nil {
		return nil, err
	}
	if !opts.NoMoves {
		return res, res.writeMoves(configs, opts.MovesFile)
	}
	res.Moves = nil
	return res, nil
}

func copyFiles(dst, src map[string][]byte) {
	for k, v := range src {
		dst[k] = v
	}
}

// deletion removes the block of m, and the blank line after it.
func deletion(m *resource) edit {
	src := m.file.src
	start, end := m.block.TypeRange.Start.Byte, m.block.CloseBraceRange.End.Byte
	for n := 0; n < 2 && end < len(src) && src[end] == '\n'; n++ {
		end++
	}
	return edit{start: start, end: end}
}

// apply makes edits to the content of c, which don't overlap, and lays out
// the result.
func apply(c *parsed, edits []edit) ([]byte, error) {
	sort.SliceStable(edits, func(i, j int) bool { return edits[i].start > edits[j].start })
	out := slices.Clone(c.src)
	last := len(out) + 1
	for _, e := range edits {
		if e.end > last {
			return nil, fmt.Errorf("%s: edits overlap at byte %d", c.name, e.start)
		}
		out = append(out[:e.start], append([]byte(e.text), out[e.end:]...)...)
		last = e.start
	}
	out = hclwrite.Format(out)
	out = blankRuns.ReplaceAll(out, []byte("\n\n"))
	out = append(bytesTrimRight(out), '\n')
	if _, diags := hclsyntax.ParseConfig(out, c.name, hcl.InitialPos); diags.HasErrors() {
		return nil, fmt.Errorf("fold wrote %s so it doesn't parse: %w", c.name, diags)
	}
	return out, nil
}

var blankRuns = regexp.MustCompile(`\n{3,}`)

func bytesTrimRight(b []byte) []byte {
	return []byte(strings.TrimRight(string(b), "\n"))
}

// references returns the edits that give the references of c, and the
// targets of its import blocks, the addresses of what is folded, but for
// those inside the blocks removed, and the blocks that name what they move
// from.
func references(c *parsed, address func(typ, label string) (string, bool), removed []edit) []edit {
	var out []edit
	visit := func(n hclsyntax.Node) hcl.Diagnostics {
		e, ok := n.(*hclsyntax.ScopeTraversalExpr)
		if !ok || len(e.Traversal) < 2 {
			return nil
		}
		attr, ok := e.Traversal[1].(hcl.TraverseAttr)
		if !ok {
			return nil
		}
		s, ok := address(e.Traversal.RootName(), attr.Name)
		if !ok {
			return nil
		}
		start, end := e.Traversal[0].SourceRange().Start.Byte, attr.SourceRange().End.Byte
		for _, r := range removed {
			if start >= r.start && end <= r.end {
				return nil
			}
		}
		out = append(out, edit{start: start, end: end, text: s})
		return nil
	}
	for _, b := range c.body.Blocks {
		switch b.Type {
		case "removed":
			continue
		case "moved":
			// What a moved block moves from is where it was.
			if to, ok := b.Body.Attributes["to"]; ok {
				_ = hclsyntax.VisitAll(to.Expr, visit)
			}
			continue
		}
		_ = hclsyntax.VisitAll(b.Body, visit)
	}
	return out
}

// writeMoves adds the moved blocks of r to the file name of configs, or
// makes it.
func (r *Result) writeMoves(configs []*parsed, name string) error {
	blocks := make([]string, len(r.Moves))
	for i, m := range r.Moves {
		blocks[i] = fmt.Sprintf("moved {\n  from = %s\n  to   = %s\n}\n", m.From, m.To)
	}
	return r.appendBlocks(configs, name, blocks)
}

// appendBlocks adds blocks, each a block's text, to the end of the file
// name of configs, as the folds left it, or makes it.
func (r *Result) appendBlocks(configs []*parsed, name string, blocks []string) error {
	if len(blocks) == 0 {
		return nil
	}
	var existing []byte
	if c, ok := r.Files[name]; ok {
		existing = c
	} else {
		for _, c := range configs {
			if c.name == name {
				existing = c.src
			}
		}
	}
	var b strings.Builder
	b.Write(existing)
	for i, block := range blocks {
		if len(existing) > 0 || i > 0 {
			if !strings.HasSuffix(b.String(), "\n") {
				b.WriteString("\n")
			}
			b.WriteString("\n")
		}
		b.WriteString(block)
	}
	out := hclwrite.Format([]byte(b.String()))
	if _, diags := hclsyntax.ParseConfig(out, name, hcl.InitialPos); diags.HasErrors() {
		return errors.New("fold wrote " + name + " so it doesn't parse: " + diags.Error())
	}
	r.Files[name] = out
	return nil
}

// stays is the note that the resources of typ with labels stay as they are,
// because why.
func stays(typ string, labels []string, why string) string {
	slices.Sort(labels)
	if len(labels) == 1 {
		return fmt.Sprintf("%s.%s stays as it is: %s", typ, labels[0], why)
	}
	return fmt.Sprintf("%s %s stay as they are: %s", typ, listLabels(labels), why)
}

// only keeps the folds at the addresses, and fails on an address that is
// none of them.
func only(folds []*fold, addresses []string) ([]*fold, error) {
	want := map[string]bool{}
	for _, a := range addresses {
		want[a] = true
	}
	var kept []*fold
	for _, f := range folds {
		if want[f.group.Address()] {
			kept = append(kept, f)
			delete(want, f.group.Address())
		}
	}
	if len(want) > 0 {
		missing := make([]string, 0, len(want))
		for a := range want {
			missing = append(missing, a)
		}
		slices.Sort(missing)
		return nil, fmt.Errorf("no group of resources to fold at %s", strings.Join(missing, ", "))
	}
	return kept, nil
}
