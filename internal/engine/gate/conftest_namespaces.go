// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// InventoryNamespace is the OPA package of the policies that judge the
// entries of the selection file, which the same --policy directories
// hold beside the policies for the generated configuration. The gate's
// conftest never runs it: such a rule is written for an entry of the
// selection, and on a generated .tf file it would raise findings of
// its own.
const InventoryNamespace = "inventory"

// packageLine matches the package clause of a Rego file, a dotted
// name.
var packageLine = regexp.MustCompile(`^\s*package\s+([A-Za-z_][A-Za-z0-9_]*(?:\.[A-Za-z_][A-Za-z0-9_]*)*)\s*$`)

// policyNamespaces returns the packages of the .rego files in the
// policy directories, sorted and without repeats, but for
// InventoryNamespace: the namespaces conftest is to run, as it has no
// flag to leave one out. It is empty, with no error, only when every
// package is inventory; with no .rego file at all it is an error, as
// conftest's own "no policies found", so that the gate fails rather
// than passes with nothing run. Directories reached by symlink are
// followed, as conftest follows them, each once, so that a loop ends. A
// package clause it can't read is an error, as guessing would leave a
// namespace unchecked without saying.
func policyNamespaces(policies []string) ([]string, error) {
	var namespaces []string
	seen := false
	visited := map[string]bool{}
	var walk func(dir string) error
	walk = func(dir string) error {
		resolved, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return err
		}
		if visited[resolved] {
			return nil
		}
		visited[resolved] = true
		entries, err := os.ReadDir(resolved)
		if err != nil {
			return err
		}
		for _, e := range entries {
			path := filepath.Join(resolved, e.Name())
			info, err := os.Stat(path)
			if err != nil {
				return err
			}
			if info.IsDir() {
				if err := walk(path); err != nil {
					return err
				}
				continue
			}
			if filepath.Ext(path) != ".rego" {
				continue
			}
			ns, err := packageOf(path)
			if err != nil {
				return err
			}
			seen = true
			if ns != InventoryNamespace && !slices.Contains(namespaces, ns) {
				namespaces = append(namespaces, ns)
			}
		}
		return nil
	}
	for _, p := range policies {
		if err := walk(p); err != nil {
			return nil, err
		}
	}
	if !seen {
		return nil, errors.New("no .rego policy files in the policy directories")
	}
	slices.Sort(namespaces)
	return namespaces, nil
}

// HasGeneratedRules reports whether the policy directories have a rule of
// a package the gate runs on generated configuration: any but
// InventoryNamespace.
func HasGeneratedRules(policies []string) (bool, error) {
	namespaces, err := policyNamespaces(policies)
	return len(namespaces) > 0, err
}

// packageOf returns the package of the Rego file at path.
func packageOf(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		line, _, _ := strings.Cut(sc.Text(), "#")
		if strings.TrimSpace(line) == "" {
			continue
		}
		if m := packageLine.FindStringSubmatch(line); m != nil {
			return m[1], nil
		}
		break
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("%s: no package clause it can read on its first line of code", path)
}
