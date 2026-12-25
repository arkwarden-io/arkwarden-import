// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/report/cfn"
	"github.com/arkwarden-io/arkwarden-import/schemas"
)

// schemaOf returns the schema in the file of the schemas package.
func schemaOf(t *testing.T, file string) *jsonschema.Resolved {
	t.Helper()
	content, err := schemas.FS.ReadFile(file)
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

func validateJSON(t *testing.T, schema *jsonschema.Resolved, content []byte) error {
	t.Helper()
	var doc any
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatal(err)
	}
	return schema.Validate(doc)
}

// fullReport is a finished report that has every field of report.json.
func fullReport() *Report {
	move := Move{Type: "aws_s3_bucket", ID: "logs", FromRoot: "aws/1/eu-west-2", From: "aws_s3_bucket.logs", ToRoot: "aws/1/global", To: "aws_s3_bucket.logs"}
	finding := Finding{Root: "aws/1/eu-west-2", Environment: "dev", Address: "aws_s3_bucket.logs", Type: "aws_s3_bucket", ID: "logs", Scope: "aws/1/eu-west-2", Service: "s3", Scanner: "trivy", Rule: "AVD-AWS-0086", Severity: "HIGH", Location: "main.tf:3", Message: "no public access block"}
	checks := []Check{
		{Name: gate.CheckFormat, Passed: true},
		{Name: gate.CheckScanners, Passed: true, Skipped: true, Reason: gate.ReasonToolMissing, Details: []string{"trivy isn't installed"}},
		{Name: gate.CheckSecrets, Passed: true, Skipped: true, Reason: gate.ReasonNotRun, Details: []string{"didn't run"}},
		{Name: gate.CheckPlan, Passed: false, Details: []string{"1 to add"}},
	}
	r := &Report{
		Ours:   []string{"web"},
		Policy: NewImportPolicy(DiscoveryPolicy{Digest: "sha256:aa", Engine: "conftest 0.71.1, OPA 1.21.1", Selected: 3, Breaking: 1, Failures: 1, Findings: []DiscoveryPolicyFinding{{Resource: "aws/1/eu-west-2 aws_s3_bucket logs", Rule: "owner", Level: "deny", Message: "no owner tag", Stage: "inventory"}}, Unjudged: 1}, PolicyFailOnWarning, true),
		Match: &Match{
			Dir:       "../terraform",
			Matched:   []MatchItem{{Aspect: "required_version", Detail: "required_version >= 1.9, < 2.0, from the repository's \"~> 1.9\""}},
			Unmatched: []MatchItem{{Aspect: "provider", Detail: "the repository requires hashicorp/aws at \"~> 5.0\", which excludes 6.67.0; kept ~> 6.67"}},
		},
		Manifest: Manifest{
			Tool:     Component{Name: "arkwarden-import", Version: "v0.1.0"},
			Engine:   Component{Name: "terraform", Version: "1.17.0"},
			Provider: Provider{Source: "registry.terraform.io/hashicorp/aws", Constraint: "~> 6.67", Version: "6.67.0", HeldBack: "terraform-aws-modules/vpc 6.0.0"},
			Modules:  []ModuleVersion{{Source: "terraform-aws-modules/vpc/aws", Version: "6.0.0", Latest: "6.1.0"}},
			Unused:   []UnusedModule{{Source: "terraform-aws-modules/sqs/aws", Version: "4.0.0", Accepts: "< 6.0"}},
		},
		Coverage: Coverage{
			Directories: []Directory{
				{
					Path: "aws/1/eu-west-2", Scope: "aws/1/eu-west-2",
					Imported: []Resource{{Address: "aws_s3_bucket.logs", ID: "logs", CloudID: "arn:aws:s3:::logs", Owner: "web", Team: "web", TeamHint: "data"}, {Address: "module.web.aws_instance.this", ID: "i-1"}},
					LeftOut:  []LeftOut{{Address: "aws_lb.web", ID: "arn:lb", Errors: []string{"Invalid combination of arguments"}, Owner: "web", Team: "web", TeamHint: "data"}},
					Secrets:  []Secret{{Variable: "aws_ssm_parameter_token_value", Address: "aws_ssm_parameter.token", Attribute: "value"}},
					Warnings: []string{"a tag is named after an access key ID"},
					Modules: []Module{
						{Name: "web", Source: "terraform-aws-modules/ec2-instance/aws", Version: "6.0.0", Resources: []string{"aws_instance.web"}},
						{Source: "terraform-aws-modules/vpc/aws", Resources: []string{"aws_vpc.a", "aws_vpc.b"}, Declined: "the module would change the plan"},
					},
					Checks: checks,
					Plans:  []Plans{{Step: "generate", Plans: 2, Shows: 1}, {Step: "gate", Plans: 1, Shows: 1}},
				},
				{Path: "aws/1/global", Imported: []Resource{{Address: "aws_iam_role.app", ID: "app"}}, MergedInto: "aws/1/merged"},
				{Path: "aws/1/us-east-1", Error: "terraform init: no network"},
			},
			Skipped:  []Skipped{{Type: "aws_main_route_table_association", Count: 1, Reason: "Terraform can't import this resource type"}},
			Excluded: []Excluded{{Type: "aws_vpc", ID: "vpc-default", Reason: "default VPC", Scope: "aws/1/eu-west-2", Owner: OwnerCloud, OwnedBy: "web", Team: "web", TeamHint: "data"}, {Type: "aws_s3_bucket", ID: "old", Reason: "in the selection file"}},
			Failures: []string{"s3 in aws/1/eu-west-2: access denied"},
			Warnings: []string{"environment prod couldn't apply"},
			NotInCloud: []NotInCloud{
				{Path: "aws/1/eu-west-2", Address: "aws_sqs_queue.gone", ID: "https://sqs/1/gone", Scope: "aws/1/eu-west-2", Environment: "dev", Removed: true},
			},
			Moved:               []Move{move},
			Departed:            []Move{move},
			IncompleteHandovers: []IncompleteHandover{{Move: Move{Type: "aws_s3_bucket", ID: "x", FromRoot: "aws/1/a", From: "aws_s3_bucket.x", ToRoot: "aws/1/b", To: "aws_s3_bucket.x"}, FailedRoot: "aws/1/b", Warning: "apply neither"}},
			KeptRoots:           []KeptRoot{{Path: "aws/1/eu-west-2", Environments: []string{"dev", "prod"}, Scope: "aws/1/eu-west-2"}},
			SplitRoots:          []SplitRoot{{Path: "aws/1/eu-west-2", Resources: 3, Threshold: 2, Roots: []string{"aws/1/eu-west-2/s3", "aws/1/eu-west-2/sqs"}, Scope: "aws/1/eu-west-2"}},
			Merges: []Merge{{
				Path: "aws/1/merged", Environments: []string{"dev", "prod"},
				Roots:  []MergedRoot{{Env: "dev", Path: "aws/1/dev"}, {Env: "prod", Path: "aws/1/prod"}},
				Merged: true, Reason: "plans the same", Shared: 3,
				Residue:   []MergeResidue{{Env: "dev", Address: "aws_s3_bucket.a", MergedAddress: "aws_s3_bucket.a_dev", Reason: "only dev has it"}},
				Variables: []string{"name"}, Checks: checks, Findings: []Finding{finding}, Unchanged: true,
				Unplanned: []string{"prod"}, Apart: []MergedRoot{{Env: "test", Path: "aws/1/test"}}, ApartReason: "merging it in failed",
			}},
			Listings: []Listing{{Scope: "aws/1/eu-west-2", Complete: false, Filters: []string{FilterTag, FilterServices}, Types: []string{"aws_s3_bucket"}}},
			CloudFormationStacks: cfn.Stacks{{
				Name: "app", ID: "arn:aws:cloudformation:eu-west-2:1:stack/app/1", Region: "eu-west-2", Status: "CREATE_COMPLETE",
				Parent: "root", Root: "aws/1/eu-west-2", NestedAs: "Child", TemplateURL: "https://s3/template", Deleted: true, Unreadable: "access denied",
				Warnings: []string{"a parameter is a secret"}, Template: "{}", RetainTemplate: "{}", RetainTemplateBytes: 2,
				Resources: []cfn.Resource{
					{
						LogicalID: "Bucket", Type: "AWS::S3::Bucket", PhysicalID: "logs", Status: "CREATE_COMPLETE", NotImportable: "no type", MustRemove: true, Acknowledged: true,
						Retain: []string{"DeletionPolicy"}, Outcome: cfn.StackImported, Reason: "imported",
						Matches: []cfn.Match{{Scope: "aws/1/eu-west-2", Type: "aws_s3_bucket", ID: "logs", Path: "aws/1/eu-west-2", Address: "aws_s3_bucket.logs"}},
					},
					{LogicalID: "Child", Type: "AWS::CloudFormation::Stack", Status: "CREATE_COMPLETE", Outcome: cfn.StackNested},
				},
				SafeToDelete: false, Blockers: []string{"Bucket must be removed"},
			}},
			Findings: []Finding{finding, {Root: "aws/1/global", Scanner: "tflint", Rule: "error"}},
			Scanners: []Scanner{{Name: "trivy", Version: "0.67.2"}},
		},
	}
	r.Finish(map[string]int{"aws_s3_bucket": 3, "aws_iam_role": 1}, map[string]int{"aws_lb": 1}, true)
	r.Tags = []TagCount{{Key: "Project", Value: "app", CoverageTotal: CoverageTotal{Discovered: 2, Imported: 1, Managed: 1, OtherTool: 1, Cloud: 1, OtherTeam: 1, OwnerUnclear: 1}}}
	r.Owners = []OwnerCount{{Owner: "web", CoverageTotal: CoverageTotal{Discovered: 2, Imported: 1, Managed: 1, OtherTool: 1, Cloud: 1, OtherTeam: 1, OwnerUnclear: 1}}}
	r.Scopes = append(r.Scopes, ScopeCount{Scope: "aws/1/eu-west-2", CoverageTotal: CoverageTotal{Discovered: 1, Managed: 1, OtherTool: 1, Cloud: 1, OtherTeam: 1, OwnerUnclear: 1}})
	r.Types = append(r.Types, TypeCount{Type: "aws_x", CoverageTotal: CoverageTotal{Discovered: 1, Managed: 1, OtherTool: 1, Cloud: 1, OtherTeam: 1, OwnerUnclear: 1}})
	r.Totals.Managed, r.Totals.OtherTool, r.Totals.Cloud = 1, 1, 1
	r.Totals.OtherTeam, r.Totals.OwnerUnclear = 1, 1
	r.Names = &Names{
		Pattern: "{workload}-{env}", Presets: []string{"azure-caf"},
		Clouds:        []NameCloud{{Cloud: "aws", Imported: 2, Judged: 1, NotJudged: 1, ConventionJudged: 2, ConventionNotJudged: 0}},
		Invalid:       []InvalidName{{Root: "aws/1/eu-west-2", Address: "aws_s3_bucket.logs", Type: "aws_s3_bucket", ID: "My_Logs", Scope: "aws/1/eu-west-2", Name: "My_Logs", Reasons: []string{"breaks the character rule: lowercase letters, numbers, periods and hyphens"}}},
		OffConvention: []OffConventionName{{Root: "aws/1/eu-west-2", Address: "aws_s3_bucket.logs", Type: "aws_s3_bucket", ID: "My_Logs", Scope: "aws/1/eu-west-2", Name: "My_Logs", Problem: "doesn't follow the convention {workload}-{env}"}},
	}
	r.Policy.AfterListing = true
	// Finish works out whether a stack is safe to delete, and what keeps it from being.
	r.CloudFormationStacks[0].Blockers = []string{"Bucket must be removed"}
	return r
}

func marshalReport(t *testing.T, r *Report) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := r.WriteJSON(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestReportJSONMatchesItsSchema(t *testing.T) {
	t.Parallel()
	schema := schemaOf(t, "report-v1.schema.json")
	sampled := sample()
	sampled.Finish(map[string]int{"aws_sqs_queue": 1}, nil, true)
	// A report with nothing in it, as an import that failed at once writes.
	empty := &Report{}
	empty.Finish(nil, nil, false)
	empty.SetExitCode(ExitCouldNotRun)
	interrupted := sample()
	interrupted.Finish(nil, nil, false)
	interrupted.SetExitCode(ExitInterrupted)
	for name, r := range map[string]*Report{"sample": sampled, "every field": fullReport(), "empty": empty, "interrupted": interrupted} {
		content := marshalReport(t, r)
		if err := validateJSON(t, schema, content); err != nil {
			t.Errorf("%s: %v\n%s", name, err, content)
		}
	}
	// report.json on disk is the same document.
	out := t.TempDir()
	if err := fullReport().WriteFiles(out); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(out, Dir, "report.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateJSON(t, schema, content); err != nil {
		t.Errorf("report.json: %v", err)
	}
}

func TestReportSchemaIsClosed(t *testing.T) {
	t.Parallel()
	schema := schemaOf(t, "report-v1.schema.json")
	content := marshalReport(t, fullReport())
	// Directories are sorted by path: the first has every field.
	directory := func(doc map[string]any) map[string]any { return doc["directories"].([]any)[0].(map[string]any) }
	stack := func(doc map[string]any) map[string]any {
		return doc["cloudformation_stacks"].([]any)[0].(map[string]any)
	}
	for name, mutate := range map[string]func(doc map[string]any){
		"top-level field":  func(doc map[string]any) { doc["x"] = 1 },
		"no tool":          func(doc map[string]any) { delete(doc, "tool") },
		"schema_version 2": func(doc map[string]any) { doc["schema_version"] = 2 },
		"exit code":        func(doc map[string]any) { doc["exit_code"] = 5 },
		"negative count":   func(doc map[string]any) { doc["totals"].(map[string]any)["imported"] = -1 },
		"directory field":  func(doc map[string]any) { directory(doc)["x"] = 1 },
		"no path":          func(doc map[string]any) { delete(directory(doc), "path") },
		"plan step":        func(doc map[string]any) { directory(doc)["plans"].([]any)[0].(map[string]any)["step"] = "plan" },
		"check reason":     func(doc map[string]any) { directory(doc)["checks"].([]any)[1].(map[string]any)["reason"] = "other" },
		"excluded owner":   func(doc map[string]any) { doc["excluded"].([]any)[0].(map[string]any)["owner"] = "me" },
		"listing filter":   func(doc map[string]any) { doc["listings"].([]any)[0].(map[string]any)["filters"] = []any{"name"} },
		"stack outcome":    func(doc map[string]any) { stack(doc)["resources"].([]any)[0].(map[string]any)["outcome"] = "gone" },
		"stack field":      func(doc map[string]any) { stack(doc)["x"] = 1 },
		"finding field":    func(doc map[string]any) { doc["findings"].([]any)[0].(map[string]any)["x"] = 1 },
		"names field":      func(doc map[string]any) { doc["names"].(map[string]any)["x"] = 1 },
		"names null list":  func(doc map[string]any) { doc["names"].(map[string]any)["invalid"] = nil },
		"names cloud": func(doc map[string]any) {
			doc["names"].(map[string]any)["clouds"].([]any)[0].(map[string]any)["cloud"] = "oracle"
		},
		"no name reasons": func(doc map[string]any) {
			delete(doc["names"].(map[string]any)["invalid"].([]any)[0].(map[string]any), "reasons")
		},
		"no scanner":       func(doc map[string]any) { delete(doc["findings"].([]any)[0].(map[string]any), "scanner") },
		"merge field":      func(doc map[string]any) { doc["merges"].([]any)[0].(map[string]any)["x"] = 1 },
		"provider version": func(doc map[string]any) { doc["provider"].(map[string]any)["version"] = 6 },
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
}

// TestReportSchemaHasTheKeysOfTheType checks that the schema describes the
// keys of Report as encoding/json writes them: the same paths and JSON
// types, and a key is required where the type doesn't leave it out when
// empty. A key added to the type, or one that changes, fails here until
// the schema has it.
func TestReportSchemaHasTheKeysOfTheType(t *testing.T) {
	t.Parallel()
	content, err := schemas.FS.ReadFile("report-v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var root map[string]any
	if err := json.Unmarshal(content, &root); err != nil {
		t.Fatal(err)
	}
	var got []string
	schemaKeys(root["$defs"].(map[string]any), root, "", &got)
	slices.Sort(got)
	want := documentKeys(reflect.TypeFor[Report]())
	if !slices.Equal(got, want) {
		var missing, extra []string
		for _, k := range want {
			if !slices.Contains(got, k) {
				missing = append(missing, k)
			}
		}
		for _, k := range got {
			if !slices.Contains(want, k) {
				extra = append(extra, k)
			}
		}
		t.Errorf("schemas/report-v1.schema.json and Report differ.\nThe type has, the schema doesn't (or differently):\n  %s\nThe schema has, the type doesn't (or differently):\n  %s",
			strings.Join(missing, "\n  "), strings.Join(extra, "\n  "))
	}
}

// TestFullReportHasEveryKey checks that fullReport, which the schema tests
// validate, has every key of the type.
func TestFullReportHasEveryKey(t *testing.T) {
	t.Parallel()
	var doc map[string]any
	if err := json.Unmarshal(marshalReport(t, fullReport()), &doc); err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	instancePaths(doc, "", have)
	for _, k := range documentKeys(reflect.TypeFor[Report]()) {
		if path, _, _ := strings.Cut(k, " "); !have[path] {
			t.Errorf("fullReport has no %s: add it, so that the schema tests check it", path)
		}
	}
}

// instancePaths records the key paths of the JSON value v, in the form
// documentKeys writes them.
func instancePaths(v any, path string, have map[string]bool) {
	switch v := v.(type) {
	case map[string]any:
		for k, e := range v {
			key := k
			if path != "" {
				key = path + "." + k
			}
			have[key] = true
			instancePaths(e, key, have)
		}
	case []any:
		for _, e := range v {
			instancePaths(e, path+"[]", have)
		}
	}
}

// schemaKeys records the keys of the object schema node, under path, in
// the form documentKeys writes them: "path type", with " omitempty" for a
// key the schema doesn't require. defs are the schema's $defs, which
// references resolve in.
func schemaKeys(defs map[string]any, node map[string]any, path string, keys *[]string) {
	node = resolveRef(defs, node)
	props, _ := node["properties"].(map[string]any)
	required := map[string]bool{}
	for _, r := range node["required"].([]any) {
		required[r.(string)] = true
	}
	for name, p := range props {
		prop := resolveRef(defs, p.(map[string]any))
		key := name
		if path != "" {
			key = path + "." + name
		}
		typ := schemaType(prop)
		var child map[string]any
		switch typ {
		case "object":
			child = prop
		case "array":
			items := resolveRef(defs, prop["items"].(map[string]any))
			typ = "array of " + schemaType(items)
			if schemaType(items) == "object" {
				child = items
			}
		}
		line := key + " " + typ
		if !required[name] {
			line += " omitempty"
		}
		*keys = append(*keys, line)
		if child != nil {
			childPath := key
			if strings.HasPrefix(typ, "array") {
				childPath += "[]"
			}
			schemaKeys(defs, child, childPath, keys)
		}
	}
}

func resolveRef(defs map[string]any, node map[string]any) map[string]any {
	ref, ok := node["$ref"].(string)
	if !ok {
		return node
	}
	return defs[strings.TrimPrefix(ref, "#/$defs/")].(map[string]any)
}

// schemaType returns the JSON type of a schema node as documentKeys names
// it: string, number, boolean, object or array. null, which some arrays
// allow, is left out, and a const or an enum has the type of its values.
func schemaType(node map[string]any) string {
	var typ string
	switch t := node["type"].(type) {
	case string:
		typ = t
	case []any:
		for _, e := range t {
			if e != "null" {
				typ = e.(string)
			}
		}
	default:
		sample := node["const"]
		if values, ok := node["enum"].([]any); ok {
			sample = values[0]
		}
		switch sample.(type) {
		case string:
			return "string"
		case float64:
			return "number"
		}
		panic(fmt.Sprintf("schema node without a type: %v", node))
	}
	if typ == "integer" {
		return "number"
	}
	return typ
}

// TestReportListsAreNeverNull checks that the lists a report always has are
// written as [], also where the import found nothing for them or a list was
// never set.
func TestReportListsAreNeverNull(t *testing.T) {
	t.Parallel()
	r := &Report{
		Directories:          []Directory{{Path: "aws/1/eu-west-2", Modules: []Module{{Source: "m"}}, LeftOut: []LeftOut{{Address: "a.b", ID: "x"}}}},
		KeptRoots:            []KeptRoot{{Path: "aws/1/eu-west-2"}},
		Merges:               []Merge{{Path: "aws/1/eu-west-2"}},
		CloudFormationStacks: cfn.Stacks{{Name: "s"}},
	}
	content := marshalReport(t, r)
	if bytes.Contains(content, []byte("null")) {
		t.Errorf("report.json has a null:\n%s", content)
	}
	var empty bytes.Buffer
	e := &Report{}
	e.Finish(nil, nil, false)
	if err := e.WriteJSON(&empty); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(empty.Bytes(), []byte(`"types": []`)) || !bytes.Contains(empty.Bytes(), []byte(`"directories": []`)) || bytes.Contains(empty.Bytes(), []byte("null")) {
		t.Errorf("an empty report has types and directories as [] and no null:\n%s", empty.Bytes())
	}
}
