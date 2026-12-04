// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/schemas"
)

const verifySchemaFile = "verify-v1.schema.json"

// verifySchemaDoc is the schema as a generic document, with its resolved
// form to validate with.
func verifySchemaDoc(t *testing.T) (map[string]any, *jsonschema.Resolved) {
	t.Helper()
	content, err := schemas.FS.ReadFile(verifySchemaFile)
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

func validateVerifyJSON(t *testing.T, schema *jsonschema.Resolved, content []byte) error {
	t.Helper()
	var doc any
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatal(err)
	}
	return schema.Validate(doc)
}

// verifyRuns are results of the kinds a verify run has, each by name: roots
// that passed, a check that failed, a root that couldn't be checked and a
// run with nothing in it.
func verifyRuns() map[string][]verifiedRoot {
	checks := gate.Gate{{Name: gate.CheckScanners, Passed: true, Findings: []gate.Finding{
		{Scanner: "trivy", Rule: "AWS-0089", Severity: "LOW", Location: "main.tf", Message: "S3 Bucket Logging", Resource: "aws_s3_bucket.logs"},
		{Scanner: "tflint", Rule: "terraform_required_version", Severity: "warning", Location: "providers.tf:1", Message: "required_version is required"},
	}}}
	managed := []engine.Managed{{Type: "aws_s3_bucket", ID: "acme-logs", Address: "aws_s3_bucket.logs"}}
	all := []report.Check{
		{Name: gate.CheckFormat, Passed: true},
		{Name: gate.CheckValidate, Passed: true},
		{Name: gate.CheckPlan, Passed: true},
		{Name: gate.CheckStandards, Passed: true},
		{Name: gate.CheckScanners, Passed: true, Skipped: true, Reason: gate.ReasonToolMissing, Details: []string{"trivy isn't installed"}},
		{Name: gate.CheckSecrets, Passed: true, Skipped: true, Reason: gate.ReasonNotRun, Details: []string{"didn't run"}},
		{Name: gate.CheckDeterminism, Passed: true},
		{Name: gate.CheckMoves, Passed: true},
	}
	return map[string][]verifiedRoot{
		"sample": {
			{Path: "aws/1/eu-west-2", Checks: all},
			{Path: "aws/eu-west-2", Environment: "prod", Checks: []report.Check{{Name: gate.CheckScanners, Passed: true}}, Findings: report.GateFindings("aws/eu-west-2", "prod", managed, checks)},
		},
		"failed check": {
			{Path: "aws/1/global", Checks: []report.Check{{Name: gate.CheckFormat, Passed: true}, {Name: gate.CheckPlan, Details: []string{"aws_iam_role.a: update"}}}},
		},
		"root not checked": {
			{Path: "aws/1/global", Environment: "dev", Error: "terraform init: registry unreachable"},
			{Path: "aws/1/eu-west-2", Checks: []report.Check{{Name: gate.CheckFormat, Passed: true}}},
		},
		"empty":   {},
		"no list": nil,
	}
}

func TestVerifyJSONMatchesItsSchema(t *testing.T) {
	t.Parallel()
	_, schema := verifySchemaDoc(t)
	for name, results := range verifyRuns() {
		content, err := marshalVerified(results)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateVerifyJSON(t, schema, content); err != nil {
			t.Errorf("%s: %v\n%s", name, err, content)
		}
		// verify.json and --format json are the same document.
		var printed bytes.Buffer
		if err := writeVerified(&printed, results, FormatJSON); err != nil {
			t.Fatal(err)
		}
		out := t.TempDir()
		if err := writeVerifiedFile(out, results); err != nil {
			t.Fatal(err)
		}
		file, err := os.ReadFile(filepath.Join(out, report.Dir, report.VerifyJSONFile))
		if err != nil {
			t.Fatal(err)
		}
		if err := validateVerifyJSON(t, schema, file); err != nil {
			t.Errorf("%s: verify.json: %v", name, err)
		}
		if string(file) != printed.String() {
			t.Errorf("%s: verify.json differs from --format json:\n%s\n%s", name, file, printed.String())
		}
	}
}

// TestVerifyJSONListsAreNeverNull checks that a root's checks are written
// as [], also where the root couldn't be checked, and a run with no result
// as an empty array.
func TestVerifyJSONListsAreNeverNull(t *testing.T) {
	t.Parallel()
	for name, results := range verifyRuns() {
		content, err := marshalVerified(results)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(content, []byte("null")) {
			t.Errorf("%s: verify.json has a null:\n%s", name, content)
		}
	}
	content, err := marshalVerified([]verifiedRoot{{Path: "a", Error: "x"}})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(content, []byte(`"checks": []`)) {
		t.Errorf("a root that couldn't be checked has no checks as []:\n%s", content)
	}
	// Writing doesn't change what the exit code is made from.
	results := []verifiedRoot{{Path: "a", Error: "x"}}
	if _, err := marshalVerified(results); err != nil || results[0].Checks != nil {
		t.Errorf("marshalVerified changed its argument: %v, %v", err, results[0].Checks)
	}
}

func TestVerifySchemaIsClosed(t *testing.T) {
	t.Parallel()
	_, schema := verifySchemaDoc(t)
	content, err := marshalVerified(verifyRuns()["sample"])
	if err != nil {
		t.Fatal(err)
	}
	root := func(doc []any, i int) map[string]any { return doc[i].(map[string]any) }
	check := func(doc []any, i int) map[string]any { return root(doc, i)["checks"].([]any)[4].(map[string]any) }
	finding := func(doc []any) map[string]any { return root(doc, 1)["findings"].([]any)[0].(map[string]any) }
	for name, mutate := range map[string]func(doc []any){
		"root field":      func(doc []any) { root(doc, 0)["x"] = 1 },
		"no path":         func(doc []any) { delete(root(doc, 0), "path") },
		"no checks":       func(doc []any) { delete(root(doc, 0), "checks") },
		"null checks":     func(doc []any) { root(doc, 0)["checks"] = nil },
		"error type":      func(doc []any) { root(doc, 0)["error"] = 1 },
		"check field":     func(doc []any) { check(doc, 0)["x"] = 1 },
		"no check name":   func(doc []any) { delete(check(doc, 0), "name") },
		"check name":      func(doc []any) { check(doc, 0)["name"] = "G9 other" },
		"check reason":    func(doc []any) { check(doc, 0)["reason"] = "other" },
		"passed type":     func(doc []any) { check(doc, 0)["passed"] = "yes" },
		"details type":    func(doc []any) { check(doc, 0)["details"] = "one" },
		"finding field":   func(doc []any) { finding(doc)["x"] = 1 },
		"no finding rule": func(doc []any) { delete(finding(doc), "rule") },
		"findings object": func(doc []any) { root(doc, 1)["findings"] = map[string]any{} },
	} {
		var doc []any
		if err := json.Unmarshal(content, &doc); err != nil {
			t.Fatal(err)
		}
		mutate(doc)
		mutated, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		if err := validateVerifyJSON(t, schema, mutated); err == nil {
			t.Errorf("%s: passed", name)
		}
	}
	for name, doc := range map[string]string{
		"an object":  `{"path": "a", "checks": []}`,
		"a string":   `"a"`,
		"a null":     `null`,
		"a non-root": `[1]`,
	} {
		if err := validateVerifyJSON(t, schema, []byte(doc)); err == nil {
			t.Errorf("%s: passed", name)
		}
	}
}

// TestVerifySchemaEnumsAreTheGatesValues checks that the check names and
// reasons the schema allows are those of the gate, so that a check or a
// reason added there fails here until the schema has it.
func TestVerifySchemaEnumsAreTheGatesValues(t *testing.T) {
	t.Parallel()
	doc, schema := verifySchemaDoc(t)
	check := doc["$defs"].(map[string]any)["check"].(map[string]any)["properties"].(map[string]any)
	enum := func(name string) []string {
		var values []string
		for _, v := range check[name].(map[string]any)["enum"].([]any) {
			values = append(values, v.(string))
		}
		slices.Sort(values)
		return values
	}
	names := []string{gate.CheckFormat, gate.CheckValidate, gate.CheckPlan, gate.CheckStandards, gate.CheckScanners, gate.CheckSecrets, gate.CheckDeterminism, gate.CheckMoves}
	slices.Sort(names)
	if got := enum("name"); !slices.Equal(got, names) {
		t.Errorf("the schema allows the check names %v, the gate has %v", got, names)
	}
	reasons := []string{string(gate.ReasonNotRun), string(gate.ReasonToolMissing)}
	slices.Sort(reasons)
	if got := enum("reason"); !slices.Equal(got, reasons) {
		t.Errorf("the schema allows the reasons %v, the gate has %v", got, reasons)
	}
	for _, name := range names {
		content, err := marshalVerified([]verifiedRoot{{Path: "a", Checks: []report.Check{{Name: name, Passed: true}}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := validateVerifyJSON(t, schema, content); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestVerifySchemaHasTheKeysOfTheTypes checks that the schema describes the
// keys of a root, a check and a finding as encoding/json writes them: the
// same names and JSON types, and a key is required where the type doesn't
// leave it out when empty. A key added to a type, or one that changes,
// fails here until the schema has it.
func TestVerifySchemaHasTheKeysOfTheTypes(t *testing.T) {
	t.Parallel()
	doc, _ := verifySchemaDoc(t)
	defs := doc["$defs"].(map[string]any)
	for name, typ := range map[string]reflect.Type{
		"root":    reflect.TypeFor[verifiedRoot](),
		"check":   reflect.TypeFor[report.Check](),
		"finding": reflect.TypeFor[report.Finding](),
	} {
		node := defs[name].(map[string]any)
		props := node["properties"].(map[string]any)
		required := map[string]bool{}
		for _, r := range node["required"].([]any) {
			required[r.(string)] = true
		}
		var got []string
		for key, p := range props {
			line := key + " " + verifySchemaType(defs, p.(map[string]any))
			if !required[key] {
				line += " omitempty"
			}
			got = append(got, line)
		}
		var want []string
		for i := range typ.NumField() {
			f := typ.Field(i)
			key, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			if key == "" || key == "-" {
				t.Fatalf("%s.%s has no json name", typ, f.Name)
			}
			line := key + " " + verifyGoType(f.Type)
			if strings.Contains(opts, "omitempty") || strings.Contains(opts, "omitzero") {
				line += " omitempty"
			}
			want = append(want, line)
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) {
			t.Errorf("schemas/%s and %s differ.\nThe schema has: %v\nThe type has:   %v", verifySchemaFile, typ, got, want)
		}
	}
}

// verifyGoType names the JSON type encoding/json writes t as: string,
// boolean, number, object, or array of one of those.
func verifyGoType(t reflect.Type) string {
	switch t.Kind() {
	case reflect.Bool:
		return "boolean"
	case reflect.String:
		return "string"
	case reflect.Int, reflect.Int64, reflect.Float64:
		return "number"
	case reflect.Struct:
		return "object"
	case reflect.Slice:
		return "array of " + verifyGoType(t.Elem())
	}
	panic("unhandled type " + t.String())
}

// verifySchemaType names the JSON type of a schema node as verifyGoType
// does; a const or an enum has the type of its values.
func verifySchemaType(defs map[string]any, node map[string]any) string {
	if ref, ok := node["$ref"].(string); ok {
		return verifySchemaType(defs, defs[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any))
	}
	if values, ok := node["enum"].([]any); ok {
		node = map[string]any{"type": map[string]string{"string": "string"}[reflect.TypeOf(values[0]).String()]}
	}
	typ, _ := node["type"].(string)
	if typ == "array" {
		return "array of " + verifySchemaType(defs, node["items"].(map[string]any))
	}
	if typ == "" {
		panic("schema node without a type")
	}
	return typ
}
