// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package catalogue_test

import (
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
)

var printUncovered = flag.Bool("print-uncovered", false, "print the uncovered types in the form the allow-list takes")

// A catalogue type has to be seen by at least one of three things
// before it can merge: a golden file (testdata/<provider>/<type>.json), a
// resource in an emulator fixture (e2e/testdata/<fixture>/*.tf, not the
// sandbox ones), or one in a sandbox fixture (e2e/testdata/sandbox/**).
// uncoveredTypes is the reviewed list of the types that have none of the
// three today. It can only shrink: a type that gains coverage must come off
// the list (the test says so), and a new type with none fails the test.
func TestEveryCatalogueTypeHasAGoldenAnEmulatorOrASandboxFixture(t *testing.T) {
	covered := fixtureTypes(t)
	providers, err := catalogue.Providers()
	if err != nil {
		t.Fatal(err)
	}
	var uncovered []string
	for _, provider := range providers {
		c := catalogue.MustBuiltin(provider)
		for _, typ := range c.Types() {
			if _, err := os.Stat(filepath.Join("testdata", provider, typ+".json")); err == nil {
				continue
			}
			if covered[typ] {
				continue
			}
			uncovered = append(uncovered, typ)
		}
	}
	sort.Strings(uncovered)
	if *printUncovered {
		for _, typ := range uncovered {
			fmt.Printf("\t%q,\n", typ)
		}
	}
	allowed := map[string]bool{}
	for _, typ := range uncoveredTypes {
		allowed[typ] = true
	}
	for _, typ := range uncovered {
		if !allowed[typ] {
			t.Errorf("%s has no golden file, emulator fixture or sandbox fixture: add one (testdata/<provider>/%s.json, or a resource in e2e/testdata), not an entry in uncoveredTypes", typ, typ)
		}
		delete(allowed, typ)
	}
	for typ := range allowed {
		t.Errorf("%s is in uncoveredTypes but is covered (or no longer in the catalogue): remove it, the list only shrinks", typ)
	}
	if !slices.IsSorted(uncoveredTypes) {
		t.Error("uncoveredTypes is not sorted")
	}
}

var resourceLine = regexp.MustCompile(`(?m)^\s*(?:resource|data)\s+"([a-z0-9_]+)"`)

// fixtureTypes is every resource type the e2e fixtures create or read.
func fixtureTypes(t *testing.T) map[string]bool {
	t.Helper()
	root := filepath.Join("..", "..", "e2e", "testdata")
	types := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".tf") {
			return err
		}
		content, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range resourceLine.FindAllStringSubmatch(string(content), -1) {
			types[m[1]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(types) < 50 {
		t.Fatalf("found only %d fixture types under %s: is the layout still the one this test reads?", len(types), root)
	}
	return types
}
