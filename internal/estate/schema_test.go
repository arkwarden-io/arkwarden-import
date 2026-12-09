// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package estate

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/arkwarden-io/arkwarden-import/schemas"
)

const schemaFile = "estate-v1.schema.json"

// schemaDoc is the schema as a generic document, with its resolved form to
// validate with.
func schemaDoc(t *testing.T) (map[string]any, *jsonschema.Resolved) {
	t.Helper()
	content, err := schemas.FS.ReadFile(schemaFile)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatal(err)
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(content, &s); err != nil {
		t.Fatal(err)
	}
	resolved, err := s.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	return doc, resolved
}

func validateJSON(t *testing.T, schema *jsonschema.Resolved, content []byte) error {
	t.Helper()
	var doc any
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatal(err)
	}
	return schema.Validate(doc)
}

// emitted returns what the command prints with --format json for each
// report: the fixture's, in full and cut by --top and --scope, and those of
// a listing with nothing in it.
func emitted(t *testing.T) map[string][]byte {
	t.Helper()
	docs := map[string][]byte{}
	write := func(name string, r *Report) {
		var b bytes.Buffer
		if err := r.Write(&b, FormatJSON); err != nil {
			t.Fatal(err)
		}
		docs[name] = b.Bytes()
	}
	write("the fixture", fixtureReport(t, Options{}))
	write("the fixture, top 2", fixtureReport(t, Options{Top: 2}))
	write("one scope", fixtureReport(t, Options{Scopes: []string{"google/*"}}))
	write("a listing of nothing", Build(&Input{}, Options{}))
	return docs
}

func TestJSONMatchesItsSchema(t *testing.T) {
	t.Parallel()
	_, schema := schemaDoc(t)
	golden, err := os.ReadFile(goldenJSON)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateJSON(t, schema, golden); err != nil {
		t.Errorf("%s: %v", goldenJSON, err)
	}
	for name, content := range emitted(t) {
		if err := validateJSON(t, schema, content); err != nil {
			t.Errorf("%s: %v\n%s", name, err, content)
		}
		// Lists with nothing in them are [], and only a coverage is null.
		if strings.Count(string(content), "null") != strings.Count(string(content), `"coverage_percent": null`) {
			t.Errorf("%s: a null that isn't a coverage:\n%s", name, content)
		}
	}
}

func TestSchemaIsClosed(t *testing.T) {
	t.Parallel()
	_, schema := schemaDoc(t)
	content := emitted(t)["the fixture"]
	ranked := func(doc map[string]any) map[string]any { return doc["ranking"].([]any)[0].(map[string]any) }
	scope := func(doc map[string]any) map[string]any { return doc["scopes"].([]any)[0].(map[string]any) }
	for name, mutate := range map[string]func(doc map[string]any){
		"a key":                  func(doc map[string]any) { doc["x"] = 1 },
		"another version":        func(doc map[string]any) { doc["schema_version"] = 2 },
		"no version":             func(doc map[string]any) { delete(doc, "schema_version") },
		"no ranking":             func(doc map[string]any) { delete(doc, "ranking") },
		"null ranking":           func(doc map[string]any) { doc["ranking"] = nil },
		"totals key":             func(doc map[string]any) { doc["totals"].(map[string]any)["x"] = 1 },
		"no total coverage":      func(doc map[string]any) { delete(doc["totals"].(map[string]any), "coverage_percent") },
		"coverage text":          func(doc map[string]any) { doc["totals"].(map[string]any)["coverage_percent"] = "26%" },
		"negative count":         func(doc map[string]any) { doc["totals"].(map[string]any)["listed"] = -1 },
		"tier counts key":        func(doc map[string]any) { doc["unmanaged_by_tier"].(map[string]any)["urgent"] = 1 },
		"scope key":              func(doc map[string]any) { scope(doc)["x"] = 1 },
		"no listing":             func(doc map[string]any) { delete(scope(doc), "listing") },
		"listing status":         func(doc map[string]any) { scope(doc)["listing"].(map[string]any)["status"] = "whole" },
		"listing key":            func(doc map[string]any) { scope(doc)["listing"].(map[string]any)["x"] = 1 },
		"unlisted types text":    func(doc map[string]any) { scope(doc)["listing"].(map[string]any)["unlisted_types"] = "2" },
		"type count tier":        func(doc map[string]any) { doc["unmanaged_by_type"].([]any)[0].(map[string]any)["tier"] = "urgent" },
		"type count key":         func(doc map[string]any) { doc["unmanaged_by_type"].([]any)[0].(map[string]any)["x"] = 1 },
		"ranked key":             func(doc map[string]any) { ranked(doc)["tags"] = map[string]string{"a": "b"} },
		"ranked tier":            func(doc map[string]any) { ranked(doc)["tier"] = "urgent" },
		"no ranked ID":           func(doc map[string]any) { delete(ranked(doc), "id") },
		"rank zero":              func(doc map[string]any) { ranked(doc)["rank"] = 0 },
		"reasons text":           func(doc map[string]any) { ranked(doc)["reasons"] = "tier:iam" },
		"null reasons":           func(doc map[string]any) { ranked(doc)["reasons"] = nil },
		"ranking an object":      func(doc map[string]any) { doc["ranking"] = map[string]any{} },
		"scopes of another type": func(doc map[string]any) { doc["scopes"] = []any{1} },
	} {
		var doc map[string]any
		if err := json.Unmarshal(content, &doc); err != nil {
			t.Fatal(err)
		}
		mutate(doc)
		mutated, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateJSON(t, schema, mutated); err == nil {
			t.Errorf("%s: passed", name)
		}
	}
	// What the schema allows: no coverage (null), no name, a scope left
	// out, and a listing that can't say how many types it left out.
	var doc map[string]any
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatal(err)
	}
	doc["totals"].(map[string]any)["coverage_percent"] = nil
	delete(ranked(doc), "name")
	delete(ranked(doc), "scope")
	delete(scope(doc)["listing"].(map[string]any), "unlisted_types")
	allowed, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := validateJSON(t, schema, allowed); err != nil {
		t.Errorf("optional keys left out: %v", err)
	}
}

// TestSchemaHasTheKeysOfTheTypes: each object of the schema has the keys of
// the type that is written as it, and the tiers are the code's.
func TestSchemaHasTheKeysOfTheTypes(t *testing.T) {
	t.Parallel()
	doc, _ := schemaDoc(t)
	defs := doc["$defs"].(map[string]any)
	for name, typ := range map[string]reflect.Type{
		"counts":     reflect.TypeFor[Counts](),
		"tierCounts": reflect.TypeFor[TierCounts](),
		"listing":    reflect.TypeFor[Listing](),
		"scope":      reflect.TypeFor[ScopeSummary](),
		"typeCount":  reflect.TypeFor[TypeCount](),
		"ranked":     reflect.TypeFor[Ranked](),
	} {
		props := defs[name].(map[string]any)["properties"].(map[string]any)
		var want, got []string
		for key := range props {
			got = append(got, key)
		}
		want = jsonKeys(typ)
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(want, got) {
			t.Errorf("%s: the schema has %v, the type writes %v", name, got, want)
		}
	}
	top := doc["properties"].(map[string]any)
	var got []string
	for key := range top {
		got = append(got, key)
	}
	want := jsonKeys(reflect.TypeFor[Report]())
	slices.Sort(want)
	slices.Sort(got)
	if !slices.Equal(want, got) {
		t.Errorf("the document: the schema has %v, the type writes %v", got, want)
	}

	var tiers []string
	for _, tier := range defs["tier"].(map[string]any)["enum"].([]any) {
		tiers = append(tiers, tier.(string))
	}
	var codes []string
	for _, tier := range Tiers {
		codes = append(codes, string(tier))
	}
	if !slices.Equal(tiers, codes) {
		t.Errorf("tiers in the schema %v, in the code %v", tiers, codes)
	}
}

// jsonKeys returns the keys a struct is written with, those of an embedded
// struct among them.
func jsonKeys(typ reflect.Type) []string {
	var keys []string
	for field := range typ.Fields() {
		if field.Anonymous {
			keys = append(keys, jsonKeys(field.Type)...)
			continue
		}
		if name, _, _ := strings.Cut(field.Tag.Get("json"), ","); name != "" && name != "-" {
			keys = append(keys, name)
		}
	}
	return keys
}
