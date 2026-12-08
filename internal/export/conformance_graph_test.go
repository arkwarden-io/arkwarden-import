// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"os"
	"path/filepath"
	"testing"
)

// The graph documents of the conformance cases, which the packages for other
// languages read, are valid against the schema this repository publishes.
func TestConformanceGraphDocumentsAreValid(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob(filepath.Join("..", "..", "conformance", "documents", "graph", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no conformance graph documents: %v", err)
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if err := validate(DocGraph, content); err != nil {
			t.Errorf("%s: %v", filepath.Base(file), err)
		}
	}
}
