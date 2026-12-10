// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/hashicorp/go-version"
	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	tfjson "github.com/hashicorp/terraform-json"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/run"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// moduleOutputs are the attributes a generated module outputs for each of
// its resources, where the resource has them: the ones references between
// resources use (see addReferencesSkipping).
var moduleOutputs = []string{"id", "arn", "name", "bucket"}

// cluster is a resource and its child resources: resources whose type
// extends its type and that refer to it, such as an S3 bucket's versioning.
type cluster struct {
	members []hclfile.Resource // the parent first, then children in address order
	slots   []string           // each member's name inside the module
}

// slotAddress is a member's address inside the module.
func (c *cluster) slotAddress(i int) []string {
	return []string{AddressType(c.members[i].Address), c.slots[i]}
}

// shapeOf describes what a cluster's module must look like: each member's
// type, arguments and nested blocks.
func (c *cluster) shape() string {
	var b strings.Builder
	for i, m := range c.members {
		fmt.Fprintf(&b, "%s.%s{%s}", AddressType(m.Address), c.slots[i], bodyShape(m.Syntax.Body))
	}
	return b.String()
}

func bodyShape(body *hclsyntax.Body) string {
	names := make([]string, 0, len(body.Attributes))
	for name := range body.Attributes {
		names = append(names, name)
	}
	sort.Strings(names)
	var b strings.Builder
	b.WriteString(strings.Join(names, ","))
	for _, block := range body.Blocks {
		fmt.Fprintf(&b, ";%s{%s}", block.Type, bodyShape(block.Body))
	}
	return b.String()
}

// moduleInput is an argument a generated module takes as a variable.
type moduleInput struct {
	variable string
	ty       cty.Type // cty.DynamicPseudoType if unknown
	what     string   // for the description
	values   []hclwrite.Tokens
	// sensitive is set when a value reads a root variable, which only
	// secrets do (see useVariables): the module's variable is then too.
	sensitive bool
}

// moduleGroup is clusters of one shape, which share a module.
type moduleGroup struct {
	clusters []*cluster
	name     string // the module's directory name
	main     []byte
	inputs   []moduleInput
	outputs  []string // output names, sorted
	// variables and outputsFile are variables.tf and outputs.tf.
	variables   []byte
	outputsFile []byte
	// importIDs, if set, are the import IDs of each cluster's members by
	// slot: the module imports them itself, from imports.tf, by the
	// import_ids its calls pass (see Options.ModuleImports). nil: the
	// root's imports.tf imports into the module's resources.
	importIDs []map[string]string
	// imports is the module's imports.tf, set with importIDs.
	imports []byte
}

// modularize moves clusters of resources that occur at least twice with the
// same shape into a generated local module under modulesDir, one call per
// cluster. Values the clusters share stay in the module; values that differ,
// or refer to anything outside the cluster, become variables. It returns
// the module directories it wrote, and holds the ones it calls in refs
// (see ModuleRefs.hold); it changes nothing when no shape repeats. A shape
// whose module can't be built, or whose resources something outside refers
// to in a way the module can't follow, stays in the root, and the others
// still move: skipped says, for each such shape, which and why.
func modularize(ws *run.Workspace, modulesDir string, refs *ModuleRefs, taken Names, schemas *tfjson.ProviderSchemas, moduleImports bool) (created []string, changed bool, skipped []string, err error) {
	generated, err := ws.Load(rootfile.GeneratedFileName)
	if err != nil {
		return nil, false, nil, err
	}
	groups := groupClusters(findClusters(generated))
	if len(groups) == 0 {
		return nil, false, nil, nil
	}
	if moduleImports {
		if err := assignImportIDs(ws, groups); err != nil {
			return nil, false, nil, err
		}
	}
	groups, skipped, err = buildableGroups(generated, groups, schemas)
	if err != nil || len(groups) == 0 {
		return nil, false, skipped, err
	}
	created, err = writeModules(ws, modulesDir, refs, groups)
	if err != nil {
		return created, false, skipped, err
	}
	if err := rewriteRoot(ws, generated, groups, modulesDir, taken); err != nil {
		return created, false, skipped, err
	}
	return created, true, skipped, nil
}

// buildableGroups builds the module of each of groups and returns those that
// can move into one, with a line for each of the others saying which it is
// and why it stays in the root. A group's module and its calls depend on the
// others only through references between their resources: what a skipped
// group leaves in the root is referred to by its root address, which the
// calls of the other groups pass as they are, and what the others move is
// referred to by outputs, which a group is skipped for lacking (see
// unfollowableGroups).
func buildableGroups(generated *hclfile.File, groups []*moduleGroup, schemas *tfjson.ProviderSchemas) ([]*moduleGroup, []string, error) {
	why := map[*moduleGroup]string{}
	var built []*moduleGroup
	for _, g := range groups {
		ok, err := buildModule(g, schemas)
		if err != nil {
			return nil, nil, err
		}
		if !ok {
			why[g] = "a value that differs between its clusters refers to a resource inside its cluster, which a variable can't pass"
			continue
		}
		built = append(built, g)
	}
	for g, reason := range unfollowableGroups(generated, built) {
		why[g] = reason
	}
	var lifted []*moduleGroup
	var skipped []string
	for _, g := range groups {
		if reason, ok := why[g]; ok {
			skipped = append(skipped, g.skipped(reason))
			continue
		}
		lifted = append(lifted, g)
	}
	return lifted, skipped, nil
}

// skipped is the warning for a group that stays in the root: its clusters,
// by their parents' addresses, and why.
func (g *moduleGroup) skipped(why string) string {
	const shown = 3
	parents := make([]string, 0, len(g.clusters))
	for _, c := range g.clusters {
		parents = append(parents, c.members[0].Address)
	}
	list := strings.Join(parents[:min(shown, len(parents))], ", ")
	if len(parents) > shown {
		list += fmt.Sprintf(" and %d more", len(parents)-shown)
	}
	return fmt.Sprintf("%s%d clusters of %s stay in the root, not in a local module: %s", localModuleMark, len(parents), list, why)
}

// localModuleMark starts each of the warnings of local modules.
const localModuleMark = "local modules: "

// writeModules writes the module directory of each of groups, holding it in
// refs, and returns those it wrote: the others are another root's.
func writeModules(ws *run.Workspace, modulesDir string, refs *ModuleRefs, groups []*moduleGroup) ([]string, error) {
	versions, err := moduleVersionsFile(ws, nil)
	if err != nil {
		return nil, err
	}
	var importingVersions []byte
	for _, g := range groups {
		if g.importIDs != nil {
			if importingVersions, err = moduleVersionsFile(ws, tfrun.ModuleImportsMinimum); err != nil {
				return nil, err
			}
			break
		}
	}
	var created []string
	for _, g := range groups {
		path := filepath.Join(modulesDir, g.name)
		versions := versions
		if g.importIDs != nil {
			versions = importingVersions
		}
		wrote, err := refs.Hold(ws.Dir, path, func(at string) error { return writeModule(at, g, versions) })
		if err != nil {
			return created, err
		}
		if wrote {
			created = append(created, path)
		}
	}
	return created, nil
}

// findClusters finds each resource's children: resources whose type is the
// resource's type plus a suffix and that refer to it. A child goes to the
// parent with the longest type, the first by address of those; a resource
// with children isn't a child.
func findClusters(f *hclfile.File) []*cluster {
	// A resource of another configuration of its provider, such as one
	// without the default tags (see applyTagLift), would need it passed to
	// the module: it stays in the root.
	resources := slices.DeleteFunc(f.Resources(), aliasedProvider)
	byAddress := map[string]hclfile.Resource{}
	for _, r := range resources {
		byAddress[r.Address] = r
	}
	children := map[string][]hclfile.Resource{}
	isChild := map[string]bool{}
	for _, r := range resources {
		parent := ""
		for _, ref := range referencedAddresses(r.Syntax.Body) {
			p, ok := byAddress[ref]
			if !ok || p.Address == r.Address || !strings.HasPrefix(AddressType(r.Address), AddressType(p.Address)+"_") {
				continue
			}
			pt, parentT := AddressType(p.Address), AddressType(parent)
			if parent == "" || len(pt) > len(parentT) || (len(pt) == len(parentT) && p.Address < parent) {
				parent = p.Address
			}
		}
		if parent != "" {
			children[parent] = append(children[parent], r)
			isChild[r.Address] = true
		}
	}
	var clusters []*cluster
	for _, r := range resources {
		kids := children[r.Address]
		if len(kids) == 0 || isChild[r.Address] {
			continue
		}
		sort.Slice(kids, func(i, j int) bool { return kids[i].Address < kids[j].Address })
		c := &cluster{members: append([]hclfile.Resource{r}, kids...), slots: []string{"this"}}
		parentType := AddressType(r.Address)
		used := map[string]bool{"this": true}
		for _, k := range kids {
			base := hclfile.Label(strings.TrimPrefix(AddressType(k.Address), parentType+"_"))
			slot := base
			for n := 2; used[slot]; n++ {
				slot = fmt.Sprintf("%s_%d", base, n)
			}
			used[slot] = true
			c.slots = append(c.slots, slot)
		}
		clusters = append(clusters, c)
	}
	return clusters
}

// groupClusters returns clusters by shape, for shapes that occur at least
// twice, in a stable order.
func groupClusters(clusters []*cluster) []*moduleGroup {
	byShape := map[string][]*cluster{}
	for _, c := range clusters {
		byShape[c.shape()] = append(byShape[c.shape()], c)
	}
	shapes := make([]string, 0, len(byShape))
	for s, cs := range byShape {
		if len(cs) >= 2 {
			shapes = append(shapes, s)
		}
	}
	sort.Strings(shapes)
	groups := make([]*moduleGroup, 0, len(shapes))
	for _, s := range shapes {
		cs := byShape[s]
		sort.Slice(cs, func(i, j int) bool { return cs[i].members[0].Address < cs[j].members[0].Address })
		groups = append(groups, &moduleGroup{clusters: cs})
	}
	return groups
}

// referencedAddresses lists the resources the expressions in body refer
// to, sorted, each once.
func referencedAddresses(body *hclsyntax.Body) []string {
	addresses := collectReferencedAddresses(body, nil)
	sort.Strings(addresses)
	return slices.Compact(addresses)
}

func collectReferencedAddresses(body *hclsyntax.Body, addresses []string) []string {
	for _, attr := range body.Attributes {
		for _, t := range attr.Expr.Variables() {
			if a := hclfile.ResourceAddress(t); a != "" {
				addresses = append(addresses, a)
			}
		}
	}
	for _, b := range body.Blocks {
		addresses = collectReferencedAddresses(b.Body, addresses)
	}
	return addresses
}

// buildModule renders the module of a group: the first cluster's resources
// with members renamed to their slots, and a variable for each argument
// whose value differs between the clusters or refers outside its cluster.
// It reports false if a value that differs refers inside its cluster,
// which a variable can't pass.
func buildModule(g *moduleGroup, schemas *tfjson.ProviderSchemas) (bool, error) {
	renamed := make([][]*hclwrite.Block, len(g.clusters))
	for ci, c := range g.clusters {
		for i, m := range c.members {
			block, err := hclfile.CopyBlock(m.Write)
			if err != nil {
				return false, err
			}
			block.SetLabels([]string{AddressType(m.Address), c.slots[i]})
			for j, other := range c.members {
				renameIn(block.Body(), strings.Split(other.Address, "."), c.slotAddress(j))
			}
			renamed[ci] = append(renamed[ci], block)
		}
	}
	template := renamed[0]
	first := g.clusters[0]
	for i := range first.members {
		bodies := make([]*hclwrite.Body, len(renamed))
		for ci := range renamed {
			bodies[ci] = renamed[ci][i].Body()
		}
		prefix := first.slots[i]
		if prefix == "this" {
			prefix = ""
		}
		if !makeInputs(g, bodies, first, AddressType(first.members[i].Address), nil, prefix, schemas) {
			return false, nil
		}
	}
	f := hclwrite.NewEmptyFile()
	for i, block := range template {
		if i > 0 {
			f.Body().AppendNewline()
		}
		f.Body().AppendBlock(block)
	}
	g.main = hclwrite.Format(f.Bytes())
	for i, m := range first.members {
		for _, attr := range moduleOutputs {
			if tfrun.SchemaAttribute(schemas, AddressType(m.Address), []string{attr}) != nil {
				g.outputs = append(g.outputs, outputName(first.slots[i], attr))
			}
		}
	}
	sort.Strings(g.outputs)
	var err error
	if g.importIDs != nil {
		g.imports = addImportInput(g, first)
	}
	if g.variables, err = moduleVariablesFile(g); err != nil {
		return false, err
	}
	g.outputsFile = moduleOutputsFile(g)
	// Named after the parent's type, without its provider, and the module's
	// content, variables and outputs included: identical clusters in
	// different roots share the module, and a module with other variables
	// or outputs is another module.
	sum := sha256.New()
	for _, content := range [][]byte{g.main, g.variables, g.outputsFile} {
		sum.Write(content)
		sum.Write([]byte{0})
	}
	_, kind, _ := strings.Cut(AddressType(first.members[0].Address), "_")
	g.name = kind + "_" + hex.EncodeToString(sum.Sum(nil))[:8]
	return true, nil
}

func outputName(slot, attr string) string {
	if slot == "this" {
		return attr
	}
	return slot + "_" + attr
}

// makeInputs turns the arguments of one member's bodies (one per cluster;
// the first is the module's) that differ, or refer outside the cluster,
// into variables, and recurses into nested blocks.
func makeInputs(g *moduleGroup, bodies []*hclwrite.Body, first *cluster, resourceType string, schemaPath []string, prefix string, schemas *tfjson.ProviderSchemas) bool {
	internal := map[string]bool{}
	for j := range first.members {
		internal[strings.Join(first.slotAddress(j), ".")] = true
	}
	names := make([]string, 0, len(bodies[0].Attributes()))
	for name := range bodies[0].Attributes() {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		values := make([]hclwrite.Tokens, len(bodies))
		same := true
		for ci, body := range bodies {
			values[ci] = body.GetAttribute(name).Expr().BuildTokens(nil)
			if string(values[ci].Bytes()) != string(values[0].Bytes()) {
				same = false
			}
		}
		_, refersOutside := references(values[0], internal)
		if same && !refersOutside {
			continue
		}
		if !same {
			for _, v := range values {
				if in, _ := references(v, internal); in {
					return false
				}
			}
		}
		variable := name
		if prefix != "" {
			variable = prefix + "_" + name
		}
		sensitive := false
		for _, v := range values {
			if readsVariable(v) {
				sensitive = true
			}
		}
		g.inputs = append(g.inputs, moduleInput{
			variable:  variable,
			ty:        tfrun.AttributeTypeOrAny(schemas, resourceType, append(append([]string(nil), schemaPath...), name)),
			what:      fmt.Sprintf("%s of the module's %s", strings.Join(append(append([]string(nil), schemaPath...), name), "."), resourceType),
			values:    values,
			sensitive: sensitive,
		})
		bodies[0].SetAttributeTraversal(name, hcl.Traversal{hcl.TraverseRoot{Name: "var"}, hcl.TraverseAttr{Name: variable}})
	}
	nested := bodies[0].Blocks()
	for bi, block := range nested {
		inner := make([]*hclwrite.Body, len(bodies))
		for ci, body := range bodies {
			inner[ci] = body.Blocks()[bi].Body()
		}
		segment := block.Type()
		if count := countBlocks(nested, block.Type()); count > 1 {
			segment = fmt.Sprintf("%s_%d", block.Type(), indexOf(nested, block))
		}
		nestedPrefix := segment
		if prefix != "" {
			nestedPrefix = prefix + "_" + segment
		}
		if !makeInputs(g, inner, first, resourceType, append(append([]string(nil), schemaPath...), block.Type()), nestedPrefix, schemas) {
			return false
		}
	}
	return true
}

func countBlocks(blocks []*hclwrite.Block, typ string) int {
	n := 0
	for _, b := range blocks {
		if b.Type() == typ {
			n++
		}
	}
	return n
}

func indexOf(blocks []*hclwrite.Block, block *hclwrite.Block) int {
	i := 0
	for _, b := range blocks {
		if b == block {
			return i
		}
		if b.Type() == block.Type() {
			i++
		}
	}
	return i
}

// readsVariable reports whether tokens refer to a root variable.
func readsVariable(tokens hclwrite.Tokens) bool {
	expr, diags := hclsyntax.ParseExpression(tokens.Bytes(), "", hcl.InitialPos)
	if diags.HasErrors() {
		return false
	}
	for _, t := range expr.Variables() {
		if t.RootName() == "var" {
			return true
		}
	}
	return false
}

// references reports whether tokens refer to a resource inside the cluster
// (by its module address), and to anything outside it.
func references(tokens hclwrite.Tokens, internal map[string]bool) (inside, outside bool) {
	expr, diags := hclsyntax.ParseExpression(tokens.Bytes(), "", hcl.InitialPos)
	if diags.HasErrors() {
		return false, true
	}
	for _, t := range expr.Variables() {
		if a := hclfile.ResourceAddress(t); a != "" && internal[a] {
			inside = true
		} else {
			outside = true
		}
	}
	return inside, outside
}

// prefixRename makes the references that begin with search begin with
// replacement instead (see renameIn).
type prefixRename struct{ search, replacement []string }

// renameAll applies renames to body and its nested blocks, in order: those
// byStart, their index (see indexRenames), finds in body.
func renameAll(body *hclwrite.Body, renames []prefixRename, byStart renameIndex) {
	for _, i := range byStart.in(body) {
		renameIn(body, renames[i].search, renames[i].replacement)
	}
}

// renameIn renames references with prefix search to replacement, in body
// and its nested blocks.
func renameIn(body *hclwrite.Body, search, replacement []string) {
	for _, attr := range body.Attributes() {
		attr.Expr().RenameVariablePrefix(search, replacement)
	}
	for _, b := range body.Blocks() {
		renameIn(b.Body(), search, replacement)
	}
}

// unfollowableGroups returns, for each of groups that something outside its
// own calls refers to in a way its module can't follow, why: a reference to
// one of its resources as a whole or by an index, or to an attribute the
// module doesn't output. A reference from a resource of another group
// counts, whether or not that group moves.
func unfollowableGroups(f *hclfile.File, groups []*moduleGroup) map[*moduleGroup]string {
	outputs := map[string]bool{}
	moved := map[string]string{} // member address -> "call.slot"
	groupOf := map[string]*moduleGroup{}
	for _, g := range groups {
		for _, o := range g.outputs {
			outputs[g.name+"\x00"+o] = true
		}
		for _, c := range g.clusters {
			for i, m := range c.members {
				moved[m.Address] = c.members[0].Address + "\x00" + c.slots[i]
				groupOf[m.Address] = g
			}
		}
	}
	unfollowable := map[*moduleGroup]string{}
	for r := range f.ResourceSyntax() {
		_, isMoved := moved[r.Address]
		for _, t := range hclfile.Traversals(r.Syntax.Body) {
			target := hclfile.ResourceAddress(t)
			call, ok := moved[target]
			if !ok || (isMoved && sameCall(moved[r.Address], call)) {
				continue
			}
			g := groupOf[target]
			if _, done := unfollowable[g]; done {
				continue
			}
			attr, isAttr := "", false
			if len(t) >= 3 {
				if a, ok := t[2].(hcl.TraverseAttr); ok {
					attr, isAttr = a.Name, true
				}
			}
			if !isAttr {
				unfollowable[g] = fmt.Sprintf("%s is referred to as a whole or by an index, which no module output gives", target)
				continue
			}
			_, slot, _ := strings.Cut(call, "\x00")
			if !outputs[g.name+"\x00"+outputName(slot, attr)] {
				unfollowable[g] = fmt.Sprintf("%s.%s is referred to from outside, and the module has no output for it", target, attr)
			}
		}
	}
	return unfollowable
}

func sameCall(a, b string) bool {
	ca, _, _ := strings.Cut(a, "\x00")
	cb, _, _ := strings.Cut(b, "\x00")
	return ca == cb
}

// moduleVariablesFile renders a group's variables.tf: a variable per
// input, sensitive where the input is.
func moduleVariablesFile(g *moduleGroup) ([]byte, error) {
	variables := hclwrite.NewEmptyFile()
	for i, in := range g.inputs {
		if i > 0 {
			variables.Body().AppendNewline()
		}
		body := variables.Body().AppendNewBlock("variable", []string{in.variable}).Body()
		body.SetAttributeValue("description", cty.StringVal("The "+in.what+"."))
		tokens, err := hclfile.OptionalTypeTokens(in.ty)
		if err != nil {
			return nil, err
		}
		body.SetAttributeRaw("type", tokens)
		if in.sensitive {
			body.SetAttributeValue("sensitive", cty.True)
		}
	}
	return hclwrite.Format(variables.Bytes()), nil
}

// moduleOutputsFile renders a group's outputs.tf.
func moduleOutputsFile(g *moduleGroup) []byte {
	first := g.clusters[0]
	outputs := hclwrite.NewEmptyFile()
	for i, name := range g.outputs {
		if i > 0 {
			outputs.Body().AppendNewline()
		}
		slot, attr := "this", name
		for j, s := range first.slots {
			if s != "this" && strings.HasPrefix(name, s+"_") {
				slot, attr = first.slots[j], strings.TrimPrefix(name, s+"_")
			}
		}
		typ := ""
		for j, s := range first.slots {
			if s == slot {
				typ = AddressType(first.members[j].Address)
			}
		}
		body := outputs.Body().AppendNewBlock("output", []string{name}).Body()
		body.SetAttributeValue("description", cty.StringVal(fmt.Sprintf("The %s of the module's %s.", attr, typ)))
		body.SetAttributeTraversal("value", hcl.Traversal{hcl.TraverseRoot{Name: typ}, hcl.TraverseAttr{Name: slot}, hcl.TraverseAttr{Name: attr}})
	}
	return hclwrite.Format(outputs.Bytes())
}

// writeModule writes a group's module: main.tf, variables.tf, outputs.tf,
// versions.tf and a README, with main.tf laid out (see layout).
func writeModule(path string, g *moduleGroup, versions []byte) error {
	if err := os.MkdirAll(path, 0o755); err != nil {
		return err
	}
	first := g.clusters[0]

	var readme strings.Builder
	fmt.Fprintf(&readme, "# %s\n\nGenerated by arkwarden-import for %d resources of the same shape: ", g.name, len(g.clusters))
	types := make([]string, 0, len(first.members))
	for _, m := range first.members {
		types = append(types, "`"+AddressType(m.Address)+"`")
	}
	fmt.Fprintf(&readme, "%s.\n\n## Inputs\n\n| Name | Description |\n|---|---|\n", strings.Join(types, ", "))
	for _, in := range g.inputs {
		fmt.Fprintf(&readme, "| `%s` | %s |\n", in.variable, in.what)
	}
	readme.WriteString("\n## Outputs\n\n")
	for _, o := range g.outputs {
		fmt.Fprintf(&readme, "- `%s`\n", o)
	}
	// Laid out here, before ModuleRefs.hold moves it into place, where other
	// roots may be reading or removing modules (see hclfile.LayoutDir).
	main := g.main
	if out, ok := hclfile.Layout(main); ok {
		main = out
	}

	for name, content := range map[string][]byte{
		"main.tf":                 main,
		"variables.tf":            g.variables,
		"outputs.tf":              g.outputsFile,
		"README.md":               []byte(readme.String()),
		rootfile.VersionsFileName: versions,
		rootfile.ImportsFileName:  g.imports,
	} {
		if content == nil {
			continue
		}
		if err := os.WriteFile(filepath.Join(path, name), content, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// rewriteRoot replaces the clusters' resources in generated.tf with module
// calls, makes references to them use the modules' outputs, and imports
// into the modules.
func rewriteRoot(ws *run.Workspace, generated *hclfile.File, groups []*moduleGroup, modulesDir string, taken Names) error {
	source, err := filepath.Rel(ws.Dir, modulesDir)
	if err != nil {
		return err
	}
	resources := generated.Resources()
	used, err := usedModuleCalls(ws, generated, taken)
	if err != nil {
		return err
	}
	plan := planModuleCalls(groups, source, used)
	byStart := indexRenames(len(plan.renames), func(i int) []string { return plan.renames[i].search })
	var gone []*hclwrite.Block
	for _, r := range resources {
		if plan.movedBlocks[r.Write] {
			gone = append(gone, r.Write)
			continue
		}
		renameAll(r.Write.Body(), plan.renames, byStart)
	}
	// The last edit of the blocks there are (see RemoveBlocks).
	generated.RemoveBlocks(gone)
	for _, callBlock := range plan.calls {
		renameAll(callBlock.Body(), plan.renames, byStart)
		generated.AppendBlocks(callBlock)
	}
	ws.Save(generated)
	imports, err := ws.Load(rootfile.ImportsFileName)
	if err != nil {
		return err
	}
	redirectImports(imports, plan)
	ws.Save(imports)
	return nil
}

// usedModuleCalls returns the labels of the module calls the root already
// has, in any file or taken (a module of the root an incremental import
// adds to), which are not free for a call.
func usedModuleCalls(ws *run.Workspace, generated *hclfile.File, taken Names) (map[string]bool, error) {
	used := map[string]bool{}
	files, err := ws.ConfigFiles()
	if err != nil {
		return nil, err
	}
	for name := range run.RootNames(append(files, generated)) {
		if label, ok := strings.CutPrefix(name, "module."); ok {
			used[label] = true
		}
	}
	for name := range taken {
		if label, ok := strings.CutPrefix(name, "module."); ok {
			used[label] = true
		}
	}
	return used, nil
}

// moduleCallPlan is what rewriteRoot changes for the module calls it adds.
type moduleCallPlan struct {
	// movedBlocks are the resource blocks the modules take over.
	movedBlocks map[*hclwrite.Block]bool
	// importTo is the address each moved resource has in its module.
	importTo map[string][]string
	// importedByModule are the resources the module imports itself.
	importedByModule map[string]bool
	// renames point references to the moved resources at the modules'
	// outputs.
	renames []prefixRename
	// calls are the module call blocks, in order.
	calls []*hclwrite.Block
}

// planModuleCalls builds the module call of every cluster of groups, with
// source the path from the root to the modules' directory. A call is named
// other than those in used, which it adds to.
func planModuleCalls(groups []*moduleGroup, source string, used map[string]bool) *moduleCallPlan {
	plan := &moduleCallPlan{
		movedBlocks:      map[*hclwrite.Block]bool{},
		importTo:         map[string][]string{},
		importedByModule: map[string]bool{},
	}
	for _, g := range groups {
		for ci, c := range g.clusters {
			// Named after the parent (see hclfile.CallName); unique across
			// the root's module calls.
			base := hclfile.CallName(c.members[0].Address)
			call := base
			for n := 2; used[call]; n++ {
				call = fmt.Sprintf("%s_%d", base, n)
			}
			used[call] = true
			for i, m := range c.members {
				plan.movedBlocks[m.Write] = true
				plan.importTo[m.Address] = []string{"module", call, AddressType(m.Address), c.slots[i]}
				plan.importedByModule[m.Address] = g.importIDs != nil
				typ, name, _ := strings.Cut(m.Address, ".")
				for _, attr := range moduleOutputs {
					plan.renames = append(plan.renames, prefixRename{[]string{typ, name, attr}, []string{"module", call, outputName(c.slots[i], attr)}})
				}
			}
			callBlock := hclwrite.NewBlock("module", []string{call})
			callBlock.Body().SetAttributeValue("source", cty.StringVal(localSource(source, g.name)))
			for _, in := range g.inputs {
				value := in.values[ci]
				if hclfile.HasObjects(in.ty) {
					value = hclfile.WithoutNullAttributes(value)
				}
				callBlock.Body().SetAttributeRaw(in.variable, value)
			}
			plan.calls = append(plan.calls, callBlock)
		}
	}
	return plan
}

// redirectImports removes the import blocks of the resources a module
// imports itself, and points the others at their address in their module.
func redirectImports(imports *hclfile.File, plan *moduleCallPlan) {
	var imported []*hclwrite.Block
	for _, imp := range imports.Imports() {
		if plan.importedByModule[imp.To] {
			imported = append(imported, imp.Write)
			continue
		}
		if to, ok := plan.importTo[imp.To]; ok {
			traversal := hcl.Traversal{hcl.TraverseRoot{Name: to[0]}}
			for _, step := range to[1:] {
				traversal = append(traversal, hcl.TraverseAttr{Name: step})
			}
			imp.Write.Body().SetAttributeTraversal("to", traversal)
		}
	}
	// The last edit of the blocks there are (see RemoveBlocks).
	imports.RemoveBlocks(imported)
}

// liftModules is post-processing's module pass: it moves repeated clusters
// into generated modules under modulesDir, whose users refs counts, and
// installs them, as the module calls need. The pass keeps the change only if
// the plan is still Exact to the baseline. Undoing it releases the modules
// it wrote, but for those another root calls (see ModuleRefs). The module calls of taken are not
// reused for the calls it adds. The clusters it leaves in the root, with
// why, are added to notes once the pass is settled, unless the plan
// undoes the modules it moved the others into.
func liftModules(ctx context.Context, tf tfrun.Terraform, ws *run.Workspace, modulesDir string, refs *ModuleRefs, taken Names, moduleImports bool, notes *[]string) *tidyEdit {
	var skipped []string
	changedRoot := false
	return &tidyEdit{
		edit: func(*tidyAttempt) (edited, error) {
			schemas, err := tf.ProvidersSchema(ctx)
			if err != nil {
				return edited{}, fmt.Errorf("terraform providers schema: %w", err)
			}
			_, changed, left, err := modularize(ws, modulesDir, refs, taken, schemas, moduleImports)
			skipped, changedRoot = left, changed
			if err != nil || !changed {
				return edited{}, err
			}
			// The module calls need their modules installed.
			if err := tfrun.Init(ctx, tf); err != nil {
				return edited{}, fmt.Errorf("terraform init: %w", err)
			}
			return edited{other: true}, nil
		},
		undo: func() error { return refs.Release(ws.Dir) },
		finish: func(kept bool) error {
			if kept || !changedRoot {
				*notes = append(*notes, skipped...)
			}
			return nil
		},
	}
}

// moduleVersionsFile renders a generated module's versions.tf from its
// root's, in ws: the same providers and Terraform versions, as lower bounds
// only, as modules should (~> 6.14 becomes >= 6.14). The root pins the rest.
// A module that imports its own resources requires Terraform atLeast, which
// the others leave nil.
func moduleVersionsFile(ws *run.Workspace, atLeast *version.Version) ([]byte, error) {
	root, err := ws.Load(rootfile.VersionsFileName)
	if err != nil {
		return nil, err
	}
	f := hclwrite.NewEmptyFile()
	terraform := f.Body().AppendNewBlock("terraform", nil).Body()
	for _, b := range root.Syntax.Blocks {
		if b.Type != "terraform" {
			continue
		}
		if _, ok := b.Body.Attributes["required_version"]; !ok && atLeast != nil {
			terraform.SetAttributeValue("required_version", cty.StringVal(">= "+atLeast.String()))
		}
		if attr, ok := b.Body.Attributes["required_version"]; ok {
			if v, diags := attr.Expr.Value(nil); !diags.HasErrors() && isKnownString(v) {
				lower, err := rootfile.LowerBound(v.AsString())
				if err != nil {
					return nil, fmt.Errorf("%s: required_version: %w", root.Path, err)
				}
				terraform.SetAttributeValue("required_version", cty.StringVal(raisedTo(lower, atLeast)))
			}
		}
		for _, inner := range b.Body.Blocks {
			if inner.Type != "required_providers" {
				continue
			}
			providers := terraform.AppendNewBlock("required_providers", nil).Body()
			names := make([]string, 0, len(inner.Body.Attributes))
			for name := range inner.Body.Attributes {
				names = append(names, name)
			}
			sort.Strings(names)
			for _, name := range names {
				v, diags := inner.Body.Attributes[name].Expr.Value(nil)
				if diags.HasErrors() || !v.Type().IsObjectType() {
					return nil, fmt.Errorf("%s: required_providers.%s isn't an object", root.Path, name)
				}
				requirement := map[string]cty.Value{}
				if v.Type().HasAttribute("source") {
					requirement["source"] = v.GetAttr("source")
				}
				if v.Type().HasAttribute("version") && isKnownString(v.GetAttr("version")) {
					lower, err := rootfile.LowerBound(v.GetAttr("version").AsString())
					if err != nil {
						return nil, fmt.Errorf("%s: required_providers.%s: %w", root.Path, name, err)
					}
					requirement["version"] = cty.StringVal(lower)
				}
				providers.SetAttributeValue(name, cty.ObjectVal(requirement))
			}
		}
	}
	return hclwrite.Format(f.Bytes()), nil
}

// raisedTo returns the lower bound lower, such as ">= 1.16", raised to
// atLeast where that is later; nil atLeast leaves it.
func raisedTo(lower string, atLeast *version.Version) string {
	if atLeast == nil {
		return lower
	}
	if v, err := version.NewVersion(strings.TrimSpace(strings.TrimPrefix(lower, ">="))); err == nil && !v.LessThan(atLeast) {
		return lower
	}
	return ">= " + atLeast.String()
}

// aliasedProvider reports whether r uses a configuration of its provider
// with an alias, such as provider = aws.without_default_tags.
func aliasedProvider(r hclfile.Resource) bool {
	p, ok := r.Syntax.Body.Attributes["provider"]
	if !ok {
		return false
	}
	traversal, diags := hcl.AbsTraversalForExpr(p.Expr)
	return diags.HasErrors() || len(traversal) > 1
}

// localSource is the source of the module name in modulesDir, the path
// rel says modulesDir is at from the root that calls it. It starts with
// ./ or ../, as Terraform needs to read it as a local path, not a
// registry address: modules/name would be one.
func localSource(rel, name string) string {
	source := filepath.ToSlash(filepath.Join(rel, name))
	if !strings.HasPrefix(source, "../") {
		source = "./" + source
	}
	return source
}

// isKnownString reports whether v is a string with a value, not a null or
// unknown one, which have none to read.
func isKnownString(v cty.Value) bool {
	return v.Type() == cty.String && v.IsKnown() && !v.IsNull()
}
