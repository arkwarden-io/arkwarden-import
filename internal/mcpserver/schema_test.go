// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// schemaNode is the part of a tool's JSON schema the field-by-field
// comparison reads.
type schemaNode struct {
	Type       json.RawMessage        `json:"type"`
	Properties map[string]*schemaNode `json:"properties"`
	Required   []string               `json:"required"`
	Items      *schemaNode            `json:"items"`
	AddProps   json.RawMessage        `json:"additionalProperties"`
}

// UnmarshalJSON reads a schema, or the boolean one that allows anything or
// nothing, as a node with no type.
func (n *schemaNode) UnmarshalJSON(b []byte) error {
	if s := strings.TrimSpace(string(b)); s == "true" || s == "false" {
		*n = schemaNode{}
		return nil
	}
	type plain schemaNode
	return json.Unmarshal(b, (*plain)(n))
}

// kinds returns the JSON types n allows, without null.
func (n *schemaNode) kinds() []string {
	var one string
	if err := json.Unmarshal(n.Type, &one); err == nil {
		return []string{one}
	}
	var many []string
	_ = json.Unmarshal(n.Type, &many)
	return slices.DeleteFunc(many, func(k string) bool { return k == "null" })
}

// jsonFields returns the fields of the struct type t as encoding/json
// names them: those of an embedded struct without a name of its own come
// in its place, and a field tagged "-" or not exported is left out. A
// field with omitempty or omitzero isn't required, as the SDK infers.
func jsonFields(t reflect.Type) (fields map[string]reflect.Type, required []string) {
	fields = map[string]reflect.Type{}
	for i := range t.NumField() {
		f := t.Field(i)
		name, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" && opts == "" {
			continue
		}
		if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct {
			embedded, req := jsonFields(f.Type)
			for k, v := range embedded {
				fields[k] = v
			}
			required = append(required, req...)
			continue
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		fields[name] = f.Type
		if !strings.Contains(","+opts+",", ",omitempty,") && !strings.Contains(","+opts+",", ",omitzero,") {
			required = append(required, name)
		}
	}
	return fields, required
}

// jsonKind is the JSON type a Go type of a tool's input or output has,
// or "" for one the schema leaves open (an interface).
func jsonKind(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String:
		return "string"
	case reflect.Bool:
		return "boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "number"
	case reflect.Slice, reflect.Array:
		return "array"
	case reflect.Struct, reflect.Map:
		return "object"
	}
	return ""
}

// diffSchema returns what differs between n, the schema of a tool's
// parameters or result at path, and t, the Go type the tool decodes or
// encodes: a field only one has, a field required on one side alone, or a
// JSON type that isn't the field's. absent are the fields, by their paths,
// that the schema leaves out on purpose.
func diffSchema(path string, n *schemaNode, t reflect.Type, absent map[string]bool) []string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	var diffs []string
	if want := jsonKind(t); want != "" && n.Type != nil && !slices.Contains(n.kinds(), want) {
		return []string{fmt.Sprintf("%s: the schema has type %v, the Go type %s is %s", path, n.kinds(), t, want)}
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		if n.Items != nil {
			diffs = append(diffs, diffSchema(path+"[]", n.Items, t.Elem(), absent)...)
		}
	case reflect.Struct:
		fields, required := jsonFields(t)
		for _, name := range slices.Sorted(mapsKeys(fields)) {
			at := path + "." + name
			property, ok := n.Properties[name]
			switch {
			case absent[at]:
				if ok {
					diffs = append(diffs, at+": the schema has it, though no provider compiled in takes it")
				}
				continue
			case !ok:
				diffs = append(diffs, at+": the Go type has it, the schema doesn't")
				continue
			}
			diffs = append(diffs, diffSchema(at, property, fields[name], absent)...)
			if slices.Contains(required, name) != slices.Contains(n.Required, name) {
				diffs = append(diffs, fmt.Sprintf("%s: required is %v in the Go type and %v in the schema", at, slices.Contains(required, name), slices.Contains(n.Required, name)))
			}
		}
		for name := range n.Properties {
			if _, ok := fields[name]; !ok {
				diffs = append(diffs, path+"."+name+": the schema has it, the Go type doesn't")
			}
		}
		for _, name := range n.Required {
			if _, ok := fields[name]; !ok {
				diffs = append(diffs, path+"."+name+": the schema requires it, the Go type doesn't have it")
			}
		}
	}
	return diffs
}

func mapsKeys[V any](m map[string]V) func(yield func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

// Each tool's declared input and output schema names every field of the Go
// struct the tool decodes its arguments into or returns its result as, and
// no other, with the same JSON type and required as the struct says; the
// scope fields only some providers take are left out when none compiled in
// does (see scopeSchema). A field added to a struct and left out of the
// schema, or the other way round, can't reach the agent.
func TestToolSchemasMatchTheirStructs(t *testing.T) {
	session := connect(t, &fakeRunner{}, t.TempDir(), nil)
	res, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]struct{ in, out reflect.Type }{
		"discover":     {reflect.TypeFor[DiscoverInput](), reflect.TypeFor[SelectionSummary]()},
		"import":       {reflect.TypeFor[ImportInput](), reflect.TypeFor[ImportResult]()},
		"report":       {reflect.TypeFor[ReportInput](), nil},
		"drift":        {reflect.TypeFor[DriftInput](), reflect.TypeFor[DriftResult]()},
		"drift_accept": {reflect.TypeFor[DriftAcceptInput](), reflect.TypeFor[DriftResult]()},
		"verify":       {reflect.TypeFor[VerifyInput](), reflect.TypeFor[VerifyResult]()},
	}
	if len(res.Tools) != len(types) {
		t.Fatalf("got %d tools, the test knows %d", len(res.Tools), len(types))
	}
	// The scope fields no compiled provider takes.
	absent := map[string]bool{}
	scope := reflect.TypeFor[Scope]()
	for i := range scope.NumField() {
		if field := scope.Field(i); compiled.scopeTakers(field) != nil && len(compiled.scopeTakers(field)) == 0 {
			absent["input."+jsonName(field)] = true
		}
	}
	for _, tool := range res.Tools {
		known, ok := types[tool.Name]
		if !ok {
			t.Errorf("tool %s isn't one the test knows", tool.Name)
			continue
		}
		parse := func(schema any) *schemaNode {
			raw, err := json.Marshal(schema)
			if err != nil {
				t.Fatal(err)
			}
			var n schemaNode
			if err := json.Unmarshal(raw, &n); err != nil {
				t.Fatalf("%s: %v", tool.Name, err)
			}
			return &n
		}
		for _, diff := range diffSchema("input", parse(tool.InputSchema), known.in, absent) {
			t.Errorf("%s: %s", tool.Name, diff)
		}
		if known.out == nil {
			if tool.OutputSchema != nil {
				t.Errorf("%s: has an output schema, the test knows no result type", tool.Name)
			}
			continue
		}
		if tool.OutputSchema == nil {
			t.Errorf("%s: no output schema", tool.Name)
			continue
		}
		for _, diff := range diffSchema("output", parse(tool.OutputSchema), known.out, nil) {
			t.Errorf("%s: %s", tool.Name, diff)
		}
	}
}
