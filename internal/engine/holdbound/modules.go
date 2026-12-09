// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package holdbound

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/holdlist"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/versions"
)

// versionsFile is the file a bound is written to for a root without a
// required_providers block.
const versionsFile = "versions.tf"

// unreadable is the error of a module whose providers can't be known, and
// so can't be bounded: init would choose their releases with no bound.
func unreadable(where, why string) error {
	return fmt.Errorf("%s %s, so which HashiCorp provider releases terraform init installs for it can't be held below the breach of HashiCorp's CI: pass --lift-hashicorp-hold once HashiCorp has rotated its keys (see %s)", where, why, versions.VersionsDocs)
}

// canon is source as a key: in lower case, without the default registry's
// host.
func canon(source string) string {
	return strings.TrimPrefix(strings.ToLower(source), tfrun.DefaultRegistry+"/")
}

// moduleCall is a module block of a module.
type moduleCall struct{ name, source string }

// moduleSources is what a module's files say about its providers.
type moduleSources struct {
	// required are the sources of the module's required_providers, by
	// canon, as written.
	required map[string]string
	// all are the sources of every provider the module needs: its
	// required ones, and the implied ones of the names it uses without
	// requiring.
	all   map[string]string
	calls []moduleCall
}

// readModule reads the files of the module in dir. Configuration it can't
// read, such as JSON, fails: its providers are unknown.
func readModule(dir, where string) (*moduleSources, error) {
	for _, pattern := range []string{"*.tf.json", "*.tofu", "*.tofu.json"} {
		if found, _ := filepath.Glob(filepath.Join(dir, pattern)); len(found) > 0 {
			return nil, unreadable(where, "has "+filepath.Base(found[0])+", which isn't read for its providers")
		}
	}
	files, err := hclfile.ConfigFiles(dir)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", where, err)
	}
	m := &moduleSources{required: map[string]string{}, all: map[string]string{}}
	names := map[string]string{} // local name to source
	used := map[string]bool{}
	for _, f := range files {
		for _, b := range f.Syntax.Blocks {
			switch b.Type {
			case "terraform":
				for _, nested := range b.Body.Blocks {
					if nested.Type != "required_providers" {
						continue
					}
					for name, attr := range nested.Body.Attributes {
						source, err := requiredSource(name, attr.Expr)
						if err != nil {
							return nil, unreadable(where, fmt.Sprintf("requires provider %s %s", name, err))
						}
						names[name] = source
						m.required[canon(source)] = source
						m.all[canon(source)] = source
					}
				}
			case "resource", "data", "ephemeral", "action", "list":
				if len(b.Labels) == 2 {
					prefix, _, _ := strings.Cut(b.Labels[0], "_")
					used[prefix] = true
				}
				if attr, ok := b.Body.Attributes["provider"]; ok {
					for _, name := range rootNames(attr.Expr) {
						used[name] = true
					}
				}
			case "import":
				if attr, ok := b.Body.Attributes["provider"]; ok {
					for _, name := range rootNames(attr.Expr) {
						used[name] = true
					}
				}
			case "provider":
				if len(b.Labels) == 1 {
					used[b.Labels[0]] = true
				}
			case "module":
				if len(b.Labels) != 1 {
					continue
				}
				attr, ok := b.Body.Attributes["source"]
				if !ok {
					return nil, unreadable(where, fmt.Sprintf("calls module %s without a source", b.Labels[0]))
				}
				v, diags := attr.Expr.Value(nil)
				if diags.HasErrors() || v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
					return nil, unreadable(where, fmt.Sprintf("calls module %s with a source that isn't a literal", b.Labels[0]))
				}
				m.calls = append(m.calls, moduleCall{name: b.Labels[0], source: v.AsString()})
				if attr, ok := b.Body.Attributes["providers"]; ok {
					for _, name := range rootNames(attr.Expr) {
						used[name] = true
					}
				}
			}
		}
	}
	for name := range used {
		if _, ok := names[name]; ok || name == "terraform" {
			continue // required, or the provider built into Terraform
		}
		implied := "hashicorp/" + name
		m.all[canon(implied)] = implied
	}
	return m, nil
}

// rootNames are the names of the first steps of the references in expr.
func rootNames(expr hclsyntax.Expression) []string {
	var names []string
	for _, t := range expr.Variables() {
		names = append(names, t.RootName())
	}
	return names
}

// requiredSource returns the source of the required_providers entry name
// whose value is expr: the shorthand's and an object without one imply
// the HashiCorp provider of that name.
func requiredSource(name string, expr hclsyntax.Expression) (string, error) {
	if v, diags := expr.Value(nil); !diags.HasErrors() && !v.IsNull() && v.Type() == cty.String {
		return "hashicorp/" + name, nil // the shorthand: a version
	}
	object, ok := expr.(*hclsyntax.ObjectConsExpr)
	if !ok {
		return "", errors.New("that isn't an object with a source")
	}
	// Not evaluated whole: configuration_aliases are references.
	for _, item := range object.Items {
		if hcl.ExprAsKeyword(item.KeyExpr) != "source" {
			continue
		}
		v, diags := item.ValueExpr.Value(nil)
		if diags.HasErrors() || v.IsNull() || !v.IsKnown() || v.Type() != cty.String {
			return "", errors.New("with a source that isn't a literal")
		}
		return v.AsString(), nil
	}
	return "hashicorp/" + name, nil
}

// treeSources returns what the module in dir, and the modules it calls
// under it, need for providers: the HashiCorp sources of the whole tree by
// canon, as written, and the sources the root requires itself. Local
// modules are read where they are; any other, a registry or a git one, where
// terraform get installed it (see tfrun.InstallModules), which it does once,
// for the first.
func treeSources(ctx context.Context, dir string) (tree, required map[string]string, err error) {
	tree = map[string]string{}
	var dataDir string
	installed := map[string]string{} // by module key
	var fetched bool
	var walk func(moduleDir, key string, path []string) error
	walk = func(moduleDir, key string, path []string) error {
		where := "the root"
		if key != "" {
			where = "module " + key
		}
		abs, err := filepath.Abs(moduleDir)
		if err != nil {
			return err
		}
		if slices.Contains(path, abs) {
			return unreadable(where, "calls itself")
		}
		m, err := readModule(moduleDir, where)
		if err != nil {
			return err
		}
		if key == "" {
			required = m.required
		}
		maps.Copy(tree, m.all)
		for _, call := range m.calls {
			callKey := call.name
			if key != "" {
				callKey = key + "." + call.name
			}
			child := ""
			if strings.HasPrefix(call.source, "./") || strings.HasPrefix(call.source, "../") {
				child = filepath.Join(moduleDir, filepath.FromSlash(call.source))
			} else {
				if !fetched {
					if dataDir, err = tfrun.InstallModules(ctx); err != nil {
						return unreadable(where, "calls module "+call.name+", which has to be installed to read its providers: "+err.Error())
					}
					fetched = true
					modules, err := tfrun.InstalledModules(dir, absoluteDataDir(dir, dataDir))
					if err != nil {
						return unreadable("the root", "has a modules.json that can't be read: "+err.Error())
					}
					for _, installedModule := range modules {
						installed[installedModule.Key] = installedModule.Dir
					}
				}
				var ok bool
				if child, ok = installed[callKey]; !ok {
					return unreadable(where, "calls module "+call.name+", which terraform get didn't install")
				}
			}
			if info, err := os.Stat(child); err != nil || !info.IsDir() {
				return unreadable(where, fmt.Sprintf("calls module %s from %s, which isn't a directory", call.name, call.source))
			}
			if err := walk(child, callKey, append(path, abs)); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(dir, "", nil); err != nil {
		return nil, nil, err
	}
	return tree, required, nil
}

// absoluteDataDir is dataDir, which Terraform reads relative to its
// working directory dir.
func absoluteDataDir(dir, dataDir string) string {
	if dataDir == "" || filepath.IsAbs(dataDir) {
		return dataDir
	}
	return filepath.Join(dir, dataDir)
}

// boundTree gives the root in dir a bound for every HashiCorp provider that
// its modules need, and it has no requirement for: a provider that only a
// module requires, or that a resource implies, which no requirement of the
// root names, and which init would otherwise choose the newest release of,
// since a constraint is the root's alone to hold the whole configuration
// under. It writes each as a requirement in the root's required_providers
// block, or a new one in versions.tf, and fails where a module's providers
// aren't known.
func boundTree(ctx context.Context, dir string) error {
	tree, required, err := treeSources(ctx, dir)
	if err != nil {
		return err
	}
	var missing []string
	for key, source := range tree {
		if _, ok := required[key]; !ok && holdlist.IsHashiCorp(source) {
			missing = append(missing, key)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	slices.Sort(missing)
	files, err := hclfile.ConfigFiles(dir)
	if err != nil {
		return err
	}
	var target *hclwrite.Body
	var targetFile *hclfile.File
	taken := map[string]bool{}
	for _, f := range files {
		for _, b := range f.Edit().Body().Blocks() {
			if b.Type() != "terraform" {
				continue
			}
			for _, nested := range b.Body().Blocks() {
				if nested.Type() != "required_providers" {
					continue
				}
				target, targetFile = nested.Body(), f
				for name := range nested.Body().Attributes() {
					taken[name] = true
				}
			}
		}
	}
	if target == nil {
		targetFile, err = hclfile.LoadOptional(filepath.Join(dir, versionsFile))
		if err != nil {
			return err
		}
		if targetFile == nil {
			targetFile = hclfile.New(filepath.Join(dir, versionsFile))
		}
		if len(targetFile.Bytes()) > 0 {
			targetFile.Edit().Body().AppendNewline()
		}
		block := targetFile.Edit().Body().AppendNewBlock("terraform", nil)
		target = block.Body().AppendNewBlock("required_providers", nil).Body()
	}
	for _, key := range missing {
		source := tree[key]
		bound, err := Of(ctx, source)
		if err != nil {
			return fmt.Errorf("provider %s: %w", source, err)
		}
		if bound == nil {
			continue
		}
		// Named for its type, unless the root uses that name for another
		// provider.
		name := key[strings.LastIndex(key, "/")+1:]
		for taken[name] {
			name += "-held"
		}
		taken[name] = true
		target.SetAttributeValue(name, cty.ObjectVal(map[string]cty.Value{
			"source":  cty.StringVal(source),
			"version": cty.StringVal(Marker(bound)),
		}))
	}
	return targetFile.Save()
}
