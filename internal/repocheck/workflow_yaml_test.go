// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package repocheck

import (
	"os"
	"path/filepath"
	"testing"

	"go.yaml.in/yaml/v3"
)

// readYAML parses one of the repository's own YAML files.
func readYAML(t *testing.T, path string) map[string]any {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(content, &doc); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return doc
}

// field follows keys down nested maps and returns the value found.
func field(t *testing.T, doc any, keys ...string) any {
	t.Helper()
	for _, key := range keys {
		m, ok := doc.(map[string]any)
		if !ok {
			t.Fatalf("no map to read %q from, at %v", key, keys)
		}
		if doc, ok = m[key]; !ok {
			t.Fatalf("no %q in %v", key, keys)
		}
	}
	return doc
}
