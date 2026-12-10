// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package schemas

import (
	"encoding/json"
	"io/fs"
	"testing"
)

// idPrefix is where the schema files are served: the raw files on the
// default branch, the same place the catalogue schema and the selection
// file's $schema hint point at.
const idPrefix = "https://raw.githubusercontent.com/arkwarden-io/arkwarden-import/main/schemas/"

// TestSchemaIDsAreTheirRawURLs keeps each schema's $id equal to the address
// its own file is served at, so a tool that resolves $id finds the schema.
func TestSchemaIDsAreTheirRawURLs(t *testing.T) {
	names, err := fs.Glob(FS, "*.schema.json")
	if err != nil || len(names) == 0 {
		t.Fatalf("no schemas found: %v", err)
	}
	for _, name := range names {
		content, err := FS.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var s struct {
			ID string `json:"$id"`
		}
		if err := json.Unmarshal(content, &s); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if want := idPrefix + name; s.ID != want {
			t.Errorf("%s: $id %s, want %s", name, s.ID, want)
		}
	}
}
