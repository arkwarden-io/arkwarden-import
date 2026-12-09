// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package selection

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"go.yaml.in/yaml/v3"

	"github.com/arkwarden-io/arkwarden-import/internal/nomenclature"
	"github.com/arkwarden-io/arkwarden-import/schemas"
)

// selectionSchema returns the schema of selection files.
func selectionSchema(t *testing.T) *jsonschema.Resolved {
	t.Helper()
	content, err := schemas.FS.ReadFile("selection-v1.schema.json")
	if err != nil {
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
	return resolved
}

// validateYAML validates a YAML document against schema as JSON.
func validateYAML(t *testing.T, schema *jsonschema.Resolved, content string) error {
	t.Helper()
	var doc any
	if err := yaml.Unmarshal([]byte(content), &doc); err != nil {
		t.Fatal(err)
	}
	return schema.Validate(doc)
}

// rulesOnly is a selection file of rules alone, as a person writes one.
const rulesOnly = `version: 1
rules:
  - include: { type: aws_sqs_queue, tags: { Project: arkwarden-import-e2e } }
  - exclude: { type: aws_sqs_queue, tags: { Project: "" } }
  - exclude: { type: [aws_sns_topic, aws_sns_topic_policy], id: ["arn:*:dev-*", "arn:*:test-*"], name: "*" }
`

// everyField is a file that has every key a selection file can: what Save
// writes for it.
func everyField(t *testing.T) string {
	t.Helper()
	f := &File{
		Version:  Version,
		Policy:   &PolicyRun{Digest: "sha256:" + strings.Repeat("a", 64), Inputs: "sha256:" + strings.Repeat("b", 64), Engine: "conftest 0.71.1, OPA 1.21.1"},
		Defaults: Defaults{Include: true},
		Rules: []Rule{
			{Exclude: &Match{Type: Patterns{"aws_cloudwatch_log_group"}, ID: Patterns{"/aws/lambda/*"}, Name: Patterns{"*"}, Tags: map[string]Patterns{"env": {"dev"}}}},
			{Include: &Match{Type: Patterns{"aws_s3_bucket"}}},
		},
		Resources: []Resource{
			{Type: "aws_s3_bucket", ID: "logs", Name: "logs", Scope: "aws/123456789012/eu-west-2", Service: "s3", Tags: map[string]string{"env": "dev"}, Include: false, Reason: "managed by CloudFormation stack app", Note: "to delete", New: true,
				Policy: []PolicyFinding{{Rule: "owner-tag", Level: "deny", Message: "no owner tag", Stage: "inventory"}, {Rule: "region", Level: "warn", Message: "outside eu-west-2", Stage: "inventory"}}},
			{Type: "aws_vpc", ID: "vpc-1", Include: true},
		},
		Naming: &nomenclature.Policy{
			Preset:  nomenclature.StringList{"azure-caf", "google-blueprint"},
			Pattern: "{abbr}-{workload}-{env}-{region}-{instance}",
			Env:     nomenclature.StringList{"dev", "prod"},
			Regions: map[string]string{"uksouth": "uks"},
			Exempt:  nomenclature.StringList{"azurerm_resource_group.legacy_*"},
		},
	}
	path := filepath.Join(t.TempDir(), "selection.yaml")
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

func TestSelectionFilesMatchTheirSchema(t *testing.T) {
	t.Parallel()
	schema := selectionSchema(t)
	empty := &File{Version: Version}
	emptyPath := filepath.Join(t.TempDir(), "selection.yaml")
	if err := empty.Save(emptyPath); err != nil {
		t.Fatal(err)
	}
	emptyContent, err := os.ReadFile(emptyPath)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"edited":       edited,
		"rules only":   rulesOnly,
		"every field":  everyField(t),
		"empty":        string(emptyContent),
		"minimal":      "version: 1\n",
		"naming":       "version: 1\nnaming:\n  preset: azure-caf\n  pattern: \"{workload}-{env}\"\n  env: prod\n  exempt: aws_s3_bucket.logs\n",
		"empty naming": "version: 1\nnaming: {}\n",
	} {
		if err := validateYAML(t, schema, content); err != nil {
			t.Errorf("%s: %v\n%s", name, err, content)
		}
		// What the schema accepts, Load reads.
		if _, err := Load(write(t, content)); err != nil {
			t.Errorf("%s: Load: %v", name, err)
		}
	}
}

func TestSelectionSchemaRejectsWhatLoadRejects(t *testing.T) {
	t.Parallel()
	schema := selectionSchema(t)
	// Load is more lenient about these: it fills in what a file leaves out
	// and reads the text of a scalar, which the schema asks for properly.
	schemaOnly := []string{"no id", "no include", "include as text", "patterns as number", "policy header without digest", "policy digest not sha256", "policy header without inputs", "policy inputs not sha256", "finding without a message", "finding of another level", "finding of another stage"}
	for name, content := range map[string]string{
		"unknown field":                "version: 1\ndefaults:\n  include: true\nresources:\n  - type: aws_vpc\n    id: a\n    includ: true\n",
		"other version":                "version: 2\nresources: []\n",
		"no version":                   "resources: []\n",
		"rule without verb":            "version: 1\nrules:\n  - {}\nresources: []\n",
		"rule with both verbs":         "version: 1\nrules:\n  - include: { type: a }\n    exclude: { type: b }\n",
		"tag match":                    "version: 1\nrules:\n  - exclude: { tag: { ManagedBy: cloudformation } }\nresources: []\n",
		"top-level field":              "version: 1\nextra: true\n",
		"defaults field":               "version: 1\ndefaults:\n  exclude: true\n",
		"no id":                        "version: 1\nresources:\n  - type: aws_vpc\n    include: true\n",
		"no include":                   "version: 1\nresources:\n  - type: aws_vpc\n    id: a\n",
		"include as text":              "version: 1\nresources:\n  - type: aws_vpc\n    id: a\n    include: maybe\n",
		"tags as list":                 "version: 1\nresources:\n  - type: aws_vpc\n    id: a\n    include: true\n    tags: [a]\n",
		"patterns as number":           "version: 1\nrules:\n  - exclude: { type: [1] }\n",
		"unknown preset":               "version: 1\nnaming: { preset: nope }\n",
		"unknown placeholder":          "version: 1\nnaming: { pattern: \"{abbr}-{team}\" }\n",
		"no placeholder":               "version: 1\nnaming: { pattern: fixed }\n",
		"env with a space":             "version: 1\nnaming: { env: [\"a b\"] }\n",
		"region code":                  "version: 1\nnaming: { regions: { uksouth: \"u-k\" } }\n",
		"naming field":                 "version: 1\nnaming: { regex: x }\n",
		"policy header without digest": "version: 1\npolicy:\n  inputs: sha256:" + strings.Repeat("a", 64) + "\n  engine: conftest\n",
		"policy digest not sha256":     "version: 1\npolicy:\n  digest: abc\n  inputs: sha256:" + strings.Repeat("a", 64) + "\n  engine: conftest\n",
		"policy header field":          "version: 1\npolicy:\n  digest: sha256:" + strings.Repeat("a", 64) + "\n  inputs: sha256:" + strings.Repeat("a", 64) + "\n  engine: conftest\n  paths: x\n",
		"policy header without inputs": "version: 1\npolicy:\n  digest: sha256:" + strings.Repeat("a", 64) + "\n  engine: conftest\n",
		"policy inputs not sha256":     "version: 1\npolicy:\n  digest: sha256:" + strings.Repeat("a", 64) + "\n  inputs: abc\n  engine: conftest\n",
		"finding without a message":    "version: 1\nresources:\n  - type: aws_vpc\n    id: a\n    include: true\n    policy:\n      - { rule: r, level: deny, stage: inventory }\n",
		"finding of another level":     "version: 1\nresources:\n  - type: aws_vpc\n    id: a\n    include: true\n    policy:\n      - { rule: r, level: fail, message: m, stage: inventory }\n",
		"finding of another stage":     "version: 1\nresources:\n  - type: aws_vpc\n    id: a\n    include: true\n    policy:\n      - { rule: r, level: deny, message: m, stage: generated }\n",
		"finding field":                "version: 1\nresources:\n  - type: aws_vpc\n    id: a\n    include: true\n    policy:\n      - { rule: r, level: deny, message: m, stage: inventory, fix: x }\n",
	} {
		if err := validateYAML(t, schema, content); err == nil {
			t.Errorf("%s: the schema accepts it", name)
		}
		if _, err := Load(write(t, content)); err == nil && !slices.Contains(schemaOnly, name) {
			t.Errorf("%s: Load accepts it", name)
		}
	}
}

// TestSelectionSchemaHasTheKeysOfTheTypes checks that each object of the
// schema has the keys of the Go type Load reads it into, with the names
// its yaml tags give.
func TestSelectionSchemaHasTheKeysOfTheTypes(t *testing.T) {
	t.Parallel()
	content, err := schemas.FS.ReadFile("selection-v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var root struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Defs       map[string]struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(content, &root); err != nil {
		t.Fatal(err)
	}
	var defaults struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(root.Properties["defaults"], &defaults); err != nil {
		t.Fatal(err)
	}
	var policyRun struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(root.Properties["policy"], &policyRun); err != nil {
		t.Fatal(err)
	}
	var finding struct {
		Items struct {
			Properties map[string]json.RawMessage `json:"properties"`
		} `json:"items"`
	}
	if err := json.Unmarshal(root.Defs["resource"].Properties["policy"], &finding); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		typ  reflect.Type
		have map[string]json.RawMessage
	}{
		"file":       {reflect.TypeFor[File](), root.Properties},
		"defaults":   {reflect.TypeFor[Defaults](), defaults.Properties},
		"naming":     {reflect.TypeFor[nomenclature.Policy](), root.Defs["naming"].Properties},
		"rule":       {reflect.TypeFor[Rule](), root.Defs["rule"].Properties},
		"match":      {reflect.TypeFor[Match](), root.Defs["match"].Properties},
		"resource":   {reflect.TypeFor[Resource](), root.Defs["resource"].Properties},
		"policy run": {reflect.TypeFor[PolicyRun](), policyRun.Properties},
		"finding":    {reflect.TypeFor[PolicyFinding](), finding.Items.Properties},
	} {
		var want, have []string
		for i := range c.typ.NumField() {
			tag, _, _ := strings.Cut(c.typ.Field(i).Tag.Get("yaml"), ",")
			if tag != "" && tag != "-" {
				want = append(want, tag)
			}
		}
		for k := range c.have {
			have = append(have, k)
		}
		slices.Sort(want)
		slices.Sort(have)
		if !slices.Equal(want, have) {
			t.Errorf("%s: the type has the keys %v, the schema %v", name, want, have)
		}
	}
}

// TestSavedFilesNameTheirSchema checks that the file Save writes tells
// editors with the YAML language server which schema it has, in the comment
// that opens it, and that the schema is in the repository where it says.
func TestSavedFilesNameTheirSchema(t *testing.T) {
	t.Parallel()
	const hint = "# yaml-language-server: $schema=https://raw.githubusercontent.com/arkwarden-io/arkwarden-import/main/schemas/selection-v1.schema.json\n"
	if !strings.Contains(everyField(t), hint) {
		t.Errorf("the file Save writes has no line %q", strings.TrimSpace(hint))
	}
	if _, err := schemas.FS.ReadFile("selection-v1.schema.json"); err != nil {
		t.Error(err)
	}
}
