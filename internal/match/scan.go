// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package match

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
)

const (
	// maxFiles is the most .tf files a repository may have: a directory
	// with more is not one Terraform repository's root modules.
	maxFiles = 20000
	// maxFileSize is the largest .tf file read; a larger one is skipped.
	maxFileSize = 256 << 10
	// maxNesting is the deepest nesting a file may have, and the longest
	// run of unary operators: the parser recurses with both, and a
	// hostile file could overflow its stack, which nothing recovers from.
	maxNesting = 512
)

// notRoots are the directory names, anywhere under the repository, whose
// configuration is a module, an example or a test, not a root a team
// applies: its constraints and layout say little of how the team writes
// the roots it manages.
var notRoots = []string{"modules", "module", "examples", "example", "test", "tests", "fixtures"}

// resource is a resource block of a configuration file.
type resource struct {
	file, typ, label string
}

// moduleCall is a module block with a constant source.
type moduleCall struct {
	source, version string
}

// dirData is what one directory's .tf files say.
type dirData struct {
	rel          string
	files        int
	required     []string
	providers    []providerReq
	resources    []resource
	modules      []moduleCall
	localModules []string
}

// providerReq is a provider requirement with a version constraint.
type providerReq struct {
	source, version string
}

// scan reads the .tf files under dir: only their text, as configuration:
// nothing is evaluated, run or fetched, and files that may hold values
// (.tfvars, .tfstate, .tf.json, anything that isn't a plain .tf file) are
// never opened.
//
// It also returns the files it didn't read, as "path: why", in the order
// met.
func scan(dir string) (map[string]*dirData, []string, error) {
	// A link to the repository is followed here, once; the walk itself
	// never follows one.
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, nil, err
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, nil, err
	}
	if !info.IsDir() {
		return nil, nil, fmt.Errorf("%s isn't a directory", dir)
	}
	// Files are read through the root, which refuses any path that leaves
	// the repository, as through a link.
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	dirs := map[string]*dirData{}
	var skipped []string
	files := 0
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && path != dir {
				return fs.SkipDir
			}
			if path == dir {
				return err
			}
			return nil
		}
		if d.IsDir() {
			if path != dir && skippedDir(d.Name()) {
				return fs.SkipDir
			}
			return nil
		}
		name := d.Name()
		// Regular files only: a link may point anywhere.
		if !d.Type().IsRegular() || !strings.HasSuffix(name, ".tf") || strings.Contains(name, ".tfstate") || strings.Contains(name, ".tfvars") {
			return nil
		}
		if files++; files > maxFiles {
			return fmt.Errorf("has more than %d .tf files: point it at a repository's root modules", maxFiles)
		}
		within, err := filepath.Rel(dir, path)
		if err != nil {
			return nil //nolint:nilerr // not under dir: skipped
		}
		within = filepath.ToSlash(within)
		fi, err := d.Info()
		if err != nil {
			return nil //nolint:nilerr // a file that can't be read says nothing
		}
		if fi.Size() > maxFileSize {
			skipped = append(skipped, fmt.Sprintf("%s: larger than %d KiB, so not read", within, maxFileSize>>10))
			return nil
		}
		src, err := root.ReadFile(within)
		if err != nil {
			return nil //nolint:nilerr // a file that can't be read says nothing
		}
		if why := unsafeToParse(src); why != "" {
			skipped = append(skipped, fmt.Sprintf("%s: %s, so not read", within, why))
			return nil
		}
		blocks, diags := parse(name, src)
		if diags.HasErrors() {
			skipped = append(skipped, fmt.Sprintf("%s: has syntax errors, so not read", within))
			return nil
		}
		rel := filepath.Dir(within)
		data, ok := dirs[rel]
		if !ok {
			data = &dirData{rel: rel}
			dirs[rel] = data
		}
		data.files++
		data.add(name, blocks)
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return dirs, skipped, nil
}

// unsafeToParse reports why src must not be handed to the parser, or "":
// the parser recurses with nesting, a hostile file could overflow its
// stack, and nothing recovers from that. The depth comes from HCL's own
// lexer, which is linear and doesn't recurse, so a bracket inside a
// string, heredoc or comment is not counted as it would be in the bytes.
// Depth grows with every opener, template interpolation and template
// directive, and with every "?", which nests the rest of a conditional
// chain; a closer returns to the depth its opener had, and a new line
// in a brace or at the top level starts a new expression, except in the
// braces of a "for" expression, which spans lines. A template "if" or
// "for" directive nests everything up to its "endif" or "endfor", past the
// directive's own closing brace. A run of unary operators recurses too,
// so it is bounded as well, and neither a comment nor a new line ends it.
// A file the lexer rejects is not parsed either.
func unsafeToParse(src []byte) string {
	tokens, diags := hclsyntax.LexConfig(src, "", hcl.InitialPos)
	if diags.HasErrors() {
		return "has syntax errors"
	}
	scan := nestingScan{tokens: tokens, cur: nestFrame{lines: true}}
	for i, tok := range tokens {
		if scan.token(i, tok) {
			return fmt.Sprintf("nested deeper than %d levels", maxNesting)
		}
	}
	return ""
}

// nestFrame is one open bracket: the depth to return to when it closes,
// the depth its content starts at, and whether a new line in it ends an
// expression. A template directive's frame also has the directive's name,
// and any frame counts the "if" and "for" directives still open in it.
type nestFrame struct {
	outer, base int
	lines       bool
	directive   bool
	name        string
	nested      int
}

// nestingScan is unsafeToParse's walk over a file's tokens: the open
// brackets, the depth they make and the run of unary operators so far.
type nestingScan struct {
	tokens hclsyntax.Tokens
	stack  []nestFrame
	cur    nestFrame
	depth  int
	unary  int
}

// open starts the frame f inside the current one.
func (s *nestingScan) open(f nestFrame) {
	s.stack = append(s.stack, s.cur)
	f.outer, f.base = s.depth, s.depth+1
	s.cur = f
	s.depth++
}

// closeFrame ends the current frame, returning to the depth its opener
// had, and to the directive's nesting if it was a template directive.
func (s *nestingScan) closeFrame() {
	if len(s.stack) == 0 {
		return
	}
	closed := s.cur
	s.depth = closed.outer
	s.cur, s.stack = s.stack[len(s.stack)-1], s.stack[:len(s.stack)-1]
	switch {
	case !closed.directive:
	case closed.name == "if" || closed.name == "for":
		s.cur.nested++
		s.depth++
	case (closed.name == "endif" || closed.name == "endfor") && s.cur.nested > 0:
		s.cur.nested--
		s.depth--
	}
}

// opensForExpr reports whether the "{" at tokens[i] opens a "for"
// expression: its first token, past new lines and comments, is the
// identifier "for" followed by another, not an attribute named for.
func (s *nestingScan) opensForExpr(i int) bool {
	var idents int
	for _, tok := range s.tokens[i+1:] {
		switch tok.Type {
		case hclsyntax.TokenNewline, hclsyntax.TokenComment:
			if idents == 0 {
				continue
			}
			return false
		case hclsyntax.TokenIdent:
			if idents++; idents == 1 && string(tok.Bytes) != "for" {
				return false
			}
			if idents == 2 {
				return true
			}
		default:
			return false
		}
	}
	return false
}

// token takes in the token tok, at tokens[i], and reports whether it
// takes the nesting past maxNesting.
func (s *nestingScan) token(i int, tok hclsyntax.Token) bool {
	if s.cur.directive && s.cur.name == "" && tok.Type == hclsyntax.TokenIdent {
		s.cur.name = string(tok.Bytes)
	}
	switch tok.Type {
	case hclsyntax.TokenBang, hclsyntax.TokenMinus:
		s.unary++
		return s.unary > maxNesting
	case hclsyntax.TokenComment:
		return false
	case hclsyntax.TokenNewline:
		if s.cur.lines {
			s.depth, s.cur.nested = s.cur.base, 0
		}
		return false
	case hclsyntax.TokenOParen, hclsyntax.TokenOBrack, hclsyntax.TokenTemplateInterp:
		s.open(nestFrame{})
	case hclsyntax.TokenTemplateControl:
		s.open(nestFrame{directive: true})
	case hclsyntax.TokenOBrace:
		s.open(nestFrame{lines: !s.opensForExpr(i)})
	case hclsyntax.TokenCParen, hclsyntax.TokenCBrack, hclsyntax.TokenCBrace, hclsyntax.TokenTemplateSeqEnd:
		s.closeFrame()
	case hclsyntax.TokenQuestion:
		s.depth++
	}
	s.unary = 0
	return s.depth > maxNesting
}

// parse parses one file's text, and returns its blocks.
func parse(name string, src []byte) ([]*hclsyntax.Block, hcl.Diagnostics) {
	f, diags := hclsyntax.ParseConfig(src, name, hcl.InitialPos)
	if f == nil {
		return nil, diags
	}
	body, ok := f.Body.(*hclsyntax.Body)
	if !ok {
		return nil, diags
	}
	return body.Blocks, diags
}

// skippedDir reports whether a directory of this name isn't read: hidden
// ones, such as .git and .terraform, and dependencies.
func skippedDir(name string) bool {
	return strings.HasPrefix(name, ".") || name == "node_modules"
}

// add reads one file's blocks into d.
func (d *dirData) add(name string, blocks []*hclsyntax.Block) {
	for _, b := range blocks {
		switch b.Type {
		case "terraform":
			d.addTerraform(b)
		case "resource":
			if len(b.Labels) == 2 {
				d.resources = append(d.resources, resource{file: name, typ: b.Labels[0], label: b.Labels[1]})
			}
		case "module":
			d.addModule(b)
		}
	}
}

// addTerraform reads a terraform block's required_version and
// required_providers.
func (d *dirData) addTerraform(b *hclsyntax.Block) {
	if v, ok := constantString(b.Body.Attributes["required_version"]); ok {
		d.required = append(d.required, strings.TrimSpace(v))
	}
	for _, inner := range b.Body.Blocks {
		if inner.Type != "required_providers" {
			continue
		}
		for name, attr := range inner.Body.Attributes {
			value, diags := attr.Expr.Value(nil)
			if diags.HasErrors() || value.IsNull() {
				continue
			}
			source, version := "hashicorp/"+name, ""
			switch {
			case value.Type() == cty.String:
				// The legacy form: aws = "~> 5.0".
				version = value.AsString()
			case value.Type().IsObjectType():
				if value.Type().HasAttribute("source") && value.GetAttr("source").Type() == cty.String && !value.GetAttr("source").IsNull() {
					source = value.GetAttr("source").AsString()
				}
				if value.Type().HasAttribute("version") && value.GetAttr("version").Type() == cty.String && !value.GetAttr("version").IsNull() {
					version = value.GetAttr("version").AsString()
				}
			default:
				continue
			}
			if version = strings.TrimSpace(version); version != "" {
				d.providers = append(d.providers, providerReq{source: normaliseSource(source), version: version})
			}
		}
	}
}

// addModule reads a module call's source and version, when constant.
func (d *dirData) addModule(b *hclsyntax.Block) {
	source, ok := constantString(b.Body.Attributes["source"])
	if !ok {
		return
	}
	if strings.HasPrefix(source, "./") || strings.HasPrefix(source, "../") {
		d.localModules = append(d.localModules, filepath.ToSlash(filepath.Join(d.rel, filepath.FromSlash(source))))
		return
	}
	version, _ := constantString(b.Body.Attributes["version"])
	d.modules = append(d.modules, moduleCall{source: normaliseModuleSource(source), version: strings.TrimSpace(version)})
}

// constantString returns the string an attribute is set to, if it is a
// literal.
func constantString(attr *hclsyntax.Attribute) (string, bool) {
	if attr == nil {
		return "", false
	}
	v, diags := attr.Expr.Value(nil)
	if diags.HasErrors() || v.IsNull() || v.Type() != cty.String || !v.IsKnown() {
		return "", false
	}
	return v.AsString(), true
}

// defaultHosts are the registries whose host a source may leave out.
var defaultHosts = []string{"registry.terraform.io/", "registry.opentofu.org/"}

// normaliseSource returns a provider source as namespace/type, in lower
// case, without the default registries' host.
func normaliseSource(source string) string {
	source = strings.ToLower(strings.TrimSpace(source))
	for _, host := range defaultHosts {
		source = strings.TrimPrefix(source, host)
	}
	return source
}

// normaliseModuleSource returns a registry module's source without the
// default registries' host. A source that isn't a registry address stays
// as written.
func normaliseModuleSource(source string) string {
	source = strings.TrimSpace(source)
	for _, host := range defaultHosts {
		source = strings.TrimPrefix(source, host)
	}
	return source
}

// roots returns the directories that are root modules: those that no
// other directory calls as a local module, and that no modules, examples
// or tests directory holds. A repository with none, such as one of
// modules alone, counts all its directories.
func roots(dirs map[string]*dirData) []*dirData {
	called := map[string]bool{}
	for _, d := range dirs {
		for _, m := range d.localModules {
			called[m] = true
		}
	}
	var all, picked []*dirData
	for _, rel := range slices.Sorted(maps.Keys(dirs)) {
		d := dirs[rel]
		all = append(all, d)
		if called[filepath.ToSlash(rel)] || slices.ContainsFunc(strings.Split(filepath.ToSlash(rel), "/"), func(e string) bool { return slices.Contains(notRoots, e) }) {
			continue
		}
		picked = append(picked, d)
	}
	if len(picked) == 0 {
		return all
	}
	return picked
}

// errNoTerraform says the directory has no .tf file.
var errNoTerraform = errors.New("has no .tf files")
