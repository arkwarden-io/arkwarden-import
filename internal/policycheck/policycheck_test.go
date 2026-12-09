// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package policycheck

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
	"github.com/arkwarden-io/arkwarden-import/schemas"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// sample is a selection file with an entry of each kind a policy sees: a
// listed bucket with tags, one without, an excluded one, one without a
// scope, and a resource the query service lists, whose tags are unread.
func sample() *selection.File {
	return &selection.File{Version: selection.Version, Resources: []selection.Resource{
		{Type: "aws_s3_bucket", ID: "logs", Name: "logs", Scope: "aws/123456789012/eu-west-2", Service: "s3", Tags: map[string]string{"owner": "platform"}, Include: true},
		{Type: "aws_s3_bucket", ID: "scratch", Name: "scratch", Scope: "aws/123456789012/eu-west-2", Service: "s3", Include: true},
		{Type: "aws_sqs_queue", ID: "https://sqs.us-east-1.amazonaws.com/123456789012/jobs", Scope: "aws/123456789012/us-east-1", Service: "sqs", Include: false, Reason: "managed by CloudFormation stack app"},
		{Type: "azurerm_resource_group", ID: "/subscriptions/s/resourceGroups/rg", Name: "rg", Include: true},
		{Type: "aws_vpc", ID: "vpc-1", Scope: "aws/123456789012/eu-west-2", Service: "query", Include: true},
	}}
}

func TestInputsMatchTheSchema(t *testing.T) {
	t.Parallel()
	content, err := schemas.FS.ReadFile("policy-input-v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var s jsonschema.Schema
	if err := json.Unmarshal(content, &s); err != nil {
		t.Fatal(err)
	}
	schema, err := s.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	validate := func(doc any) error {
		raw, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		var v any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		return schema.Validate(v)
	}
	inputs := Inputs(sample())
	if len(inputs) != 5 {
		t.Fatalf("got %d inputs, want 5", len(inputs))
	}
	for _, in := range inputs {
		if err := validate(in); err != nil {
			t.Errorf("%s: %v", in.Resource.Key, err)
		}
	}
	// An entry with nothing but what a file must have is a valid input
	// too: lists and objects are empty, never null.
	bare := Inputs(&selection.File{Resources: []selection.Resource{{Type: "aws_vpc", ID: "v"}}})
	if err := validate(bare[0]); err != nil {
		t.Errorf("bare entry: %v", err)
	}
	// And the schema is strict.
	for name, doc := range map[string]map[string]any{
		"unknown field": {"version": 1, "resource": map[string]any{"key": "k", "provider": "p", "scope": "", "type": "t", "id": "i", "name": "", "service": "", "tags": map[string]any{}, "reason": "", "include": true, "unread": []any{}, "extra": 1}},
		"other version": {"version": 2, "resource": map[string]any{}},
		"unread other":  {"version": 1, "resource": map[string]any{"key": "k", "provider": "p", "scope": "", "type": "t", "id": "i", "name": "", "service": "", "tags": map[string]any{}, "reason": "", "include": true, "unread": []any{"name"}}},
	} {
		if err := validate(doc); err == nil {
			t.Errorf("%s: the schema accepts it", name)
		}
	}
}

// The schema has the keys of the Go type, the names its json tags give.
func TestPolicyInputSchemaHasTheKeysOfTheTypes(t *testing.T) {
	t.Parallel()
	content, err := schemas.FS.ReadFile("policy-input-v1.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var root struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Defs       struct {
			Resource struct {
				Properties map[string]json.RawMessage `json:"properties"`
				Required   []string                   `json:"required"`
			} `json:"resource"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(content, &root); err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(Inputs(sample())[0])
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Resource map[string]json.RawMessage `json:"resource"`
	}
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	keys := func(m map[string]json.RawMessage) []string {
		var k []string
		for key := range m {
			k = append(k, key)
		}
		slices.Sort(k)
		return k
	}
	if got, want := keys(root.Properties), keys(top); !slices.Equal(got, want) {
		t.Errorf("the schema has the keys %v, the input %v", got, want)
	}
	got, want := keys(root.Defs.Resource.Properties), keys(doc.Resource)
	if !slices.Equal(got, want) {
		t.Errorf("the schema's resource has the keys %v, the input's %v", got, want)
	}
	required := slices.Clone(root.Defs.Resource.Required)
	slices.Sort(required)
	if !slices.Equal(required, want) {
		t.Errorf("the schema requires %v, the input always has %v", required, want)
	}
}

func TestInputs(t *testing.T) {
	t.Parallel()
	inputs := Inputs(sample())
	var keys []string
	for _, in := range inputs {
		keys = append(keys, in.Resource.Key)
	}
	// Entries without a scope sort first.
	wantKeys := []string{
		"azurerm_resource_group /subscriptions/s/resourceGroups/rg",
		"aws/123456789012/eu-west-2 aws_s3_bucket logs",
		"aws/123456789012/eu-west-2 aws_s3_bucket scratch",
		"aws/123456789012/eu-west-2 aws_vpc vpc-1",
		"aws/123456789012/us-east-1 aws_sqs_queue https://sqs.us-east-1.amazonaws.com/123456789012/jobs",
	}
	if !slices.Equal(keys, wantKeys) {
		t.Errorf("got keys %q, want %q", keys, wantKeys)
	}
	byKey := map[string]Resource{}
	for _, in := range inputs {
		byKey[in.Resource.Key] = in.Resource
	}
	if r := byKey["azurerm_resource_group /subscriptions/s/resourceGroups/rg"]; r.Provider != "azurerm" || r.Scope != "" {
		t.Errorf("an entry without a scope: got provider %q, scope %q", r.Provider, r.Scope)
	}
	if r := byKey["aws/123456789012/eu-west-2 aws_s3_bucket logs"]; r.Provider != "aws" || r.Tags["owner"] != "platform" || len(r.Unread) != 0 {
		t.Errorf("a tagged bucket: got %+v", r)
	}
	if r := byKey["aws/123456789012/eu-west-2 aws_vpc vpc-1"]; !slices.Equal(r.Unread, []string{"tags"}) || len(r.Tags) != 0 {
		t.Errorf("a query-listed resource: got %+v, want its tags unread", r)
	}
	if r := byKey["aws/123456789012/us-east-1 aws_sqs_queue https://sqs.us-east-1.amazonaws.com/123456789012/jobs"]; r.Include || r.Reason == "" {
		t.Errorf("an excluded entry: got %+v, want it to carry include and reason", r)
	}
}

func TestInputsDoNotDependOnTheOrderOfTheFile(t *testing.T) {
	t.Parallel()
	a, b := sample(), sample()
	slices.Reverse(b.Resources)
	one, err := json.Marshal(Inputs(a))
	if err != nil {
		t.Fatal(err)
	}
	two, err := json.Marshal(Inputs(b))
	if err != nil {
		t.Fatal(err)
	}
	if string(one) != string(two) {
		t.Errorf("the order of the file changes the inputs:\n%s\n%s", one, two)
	}
	// The file itself is left as it was.
	if b.Resources[0].ID != "vpc-1" {
		t.Errorf("Inputs reordered the file's entries")
	}
}

// fakeRunner answers as conftest would: it reads the input files of the
// request, and gives each result the files' policy says. It records what
// it was asked.
type fakeRunner struct {
	got  Request
	seen []Input
	// report builds the conftest report from the inputs, by file name.
	report func(files map[string]Input) any
	err    error
}

func (f *fakeRunner) Run(_ context.Context, req Request) ([]byte, error) {
	f.got = req
	if f.err != nil {
		return nil, f.err
	}
	entries, err := os.ReadDir(req.Dir)
	if err != nil {
		return nil, err
	}
	files := map[string]Input{}
	for _, e := range entries {
		content, err := os.ReadFile(filepath.Join(req.Dir, e.Name()))
		if err != nil {
			return nil, err
		}
		var in Input
		if err := json.Unmarshal(content, &in); err != nil {
			return nil, err
		}
		files[e.Name()] = in
		f.seen = append(f.seen, in)
	}
	return json.Marshal(f.report(files))
}

type conftestResult struct {
	Filename  string          `json:"filename"`
	Namespace string          `json:"namespace"`
	Successes int             `json:"successes"`
	Warnings  []conftestEntry `json:"warnings,omitempty"`
	Failures  []conftestEntry `json:"failures,omitempty"`
}

type conftestEntry struct {
	Msg      string         `json:"msg"`
	Metadata map[string]any `json:"metadata,omitempty"`
}

// ownerPolicy is what a policy in package inventory that requires an
// owner tag, and a region in eu-west-2, says, as conftest reports it.
func ownerPolicy(files map[string]Input) any {
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	// Reverse, to give the report an order unlike the findings'.
	slices.Sort(names)
	slices.Reverse(names)
	var results []conftestResult
	for _, name := range names {
		r := files[name].Resource
		res := conftestResult{Filename: name, Namespace: Namespace, Successes: 1}
		if !slices.Contains(r.Unread, "tags") && r.Tags["owner"] == "" {
			res.Failures = append(res.Failures, conftestEntry{Msg: r.Type + " " + r.ID + " has no owner tag", Metadata: map[string]any{"query": "data.inventory.deny", "rule": "owner-tag"}})
		}
		if r.Provider == "aws" && !strings.HasSuffix(r.Scope, "/eu-west-2") {
			res.Warnings = append(res.Warnings, conftestEntry{Msg: "outside eu-west-2: " + r.Scope, Metadata: map[string]any{"query": "data.inventory.warn", "rule": "region"}})
			res.Failures = append(res.Failures, conftestEntry{Msg: "no rule name", Metadata: map[string]any{"query": "data.inventory.deny"}})
		}
		if len(res.Failures)+len(res.Warnings) == 0 {
			res.Successes = 2
		}
		results = append(results, res)
	}
	return results
}

func TestCheckGolden(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{report: ownerPolicy}
	policies := []string{filepath.Join(t.TempDir(), "policy")}
	findings, err := Check(t.Context(), runner, sample(), policies)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(runner.got.Policies, policies) {
		t.Errorf("the runner got the policies %q, want %q", runner.got.Policies, policies)
	}
	if len(runner.seen) != 5 {
		t.Errorf("the runner saw %d input files, want 5", len(runner.seen))
	}
	if _, err := os.Stat(runner.got.Dir); err == nil {
		t.Errorf("the input directory %s is left behind", runner.got.Dir)
	}
	got, err := json.MarshalIndent(findings, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	golden := filepath.Join("testdata", "findings.golden.json")
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Errorf("findings differ from %s (go test -update rewrites it):\n%s", golden, got)
	}
}

func TestCheckGivesTheSameOrderForTheSameInput(t *testing.T) {
	t.Parallel()
	policies := []string{filepath.Join(t.TempDir(), "policy")}
	var first []byte
	for i := range 5 {
		f := sample()
		if i%2 == 1 {
			slices.Reverse(f.Resources)
		}
		findings, err := Check(t.Context(), &fakeRunner{report: ownerPolicy}, f, policies)
		if err != nil {
			t.Fatal(err)
		}
		got, err := json.Marshal(findings)
		if err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = got
		} else if string(got) != string(first) {
			t.Fatalf("run %d: %s\nwant %s", i, got, first)
		}
	}
	// Within a resource: rule, then deny before warn, then message.
	findings, err := Check(t.Context(), &fakeRunner{report: ownerPolicy}, sample(), policies)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i < len(findings); i++ {
		a, b := findings[i-1], findings[i]
		if a.Resource > b.Resource || (a.Resource == b.Resource && a.Rule > b.Rule) {
			t.Errorf("findings %d and %d are out of order: %+v then %+v", i-1, i, a, b)
		}
	}
}

func TestCheckLeavesTheUnknownAlone(t *testing.T) {
	t.Parallel()
	// The query-listed VPC has no tags read: the policy gives no finding.
	findings, err := Check(t.Context(), &fakeRunner{report: ownerPolicy}, sample(), []string{filepath.Join(t.TempDir(), "p")})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range findings {
		if strings.Contains(f.Resource, "vpc-1") && f.Rule == "owner-tag" {
			t.Errorf("a resource whose tags are unread fails the owner rule: %+v", f)
		}
	}
}

func TestCheckErrors(t *testing.T) {
	t.Parallel()
	abs := []string{filepath.Join(t.TempDir(), "policy")}
	boom := errors.New("conftest: policy doesn't compile")
	for name, c := range map[string]struct {
		runner   Runner
		file     *selection.File
		policies []string
		want     string
	}{
		"no policies":   {&fakeRunner{}, sample(), nil, "no policy directory"},
		"relative path": {&fakeRunner{}, sample(), []string{"policies"}, "absolute"},
		"runner fails":  {&fakeRunner{err: boom}, sample(), abs, "doesn't compile"},
		"not json":      {rawRunner("nope"), sample(), abs, "conftest output"},
		"stray file":    {rawRunner(`[{"filename":"other.json","failures":[{"msg":"x"}]}]`), sample(), abs, "not an input file"},
		"out of range":  {rawRunner(`[{"filename":"00000099.json","failures":[{"msg":"x"}]}]`), sample(), abs, "not an input file"},
		"no rule ran":   {rawRunner(`[{"filename":"00000000.json","namespace":"inventory","successes":0}]`), sample(), abs, "no rule in package inventory"},
	} {
		_, err := Check(t.Context(), c.runner, c.file, c.policies)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: got %v, want an error with %q", name, err, c.want)
		}
	}
}

type rawRunner string

func (r rawRunner) Run(context.Context, Request) ([]byte, error) { return []byte(r), nil }

func TestCheckRunsNothingForAnEmptyFile(t *testing.T) {
	t.Parallel()
	runner := &fakeRunner{err: errors.New("must not run")}
	findings, err := Check(t.Context(), runner, &selection.File{Version: selection.Version}, []string{filepath.Join(t.TempDir(), "p")})
	if err != nil || findings != nil {
		t.Errorf("got %v, %v, want nothing", findings, err)
	}
	if runner.got.Dir != "" {
		t.Error("the runner ran")
	}
}

func TestConftestNotInstalled(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := Check(t.Context(), Conftest{}, sample(), []string{filepath.Join(t.TempDir(), "p")})
	if !errors.Is(err, ErrNoConftest) {
		t.Errorf("got %v, want ErrNoConftest", err)
	}
}

// With conftest installed, the policies run on the inputs for real: a
// policy sees input.resource, its findings are about the right entries,
// and one that calls a function the gate denies doesn't compile.
func TestConftestRunsPolicies(t *testing.T) {
	path, err := exec.LookPath(gate.ConftestBinary)
	if err != nil {
		t.Skip("conftest isn't installed")
	}
	policies := t.TempDir()
	write := func(name, rego string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(policies, name), []byte(rego), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("inventory.rego", `package inventory

import rego.v1

deny contains {"msg": sprintf("%s has no owner tag", [input.resource.id]), "rule": "owner-tag"} if {
	input.resource.include
	not "tags" in input.resource.unread
	not input.resource.tags.owner
}

warn contains sprintf("%s is outside eu-west-2", [input.resource.id]) if {
	input.resource.provider == "aws"
	not endswith(input.resource.scope, "/eu-west-2")
}
`)
	// A policy in another package isn't run.
	write("other.rego", "package other\n\nimport rego.v1\n\ndeny contains \"not for this stage\"\n")
	findings, err := Check(t.Context(), Conftest{Path: path}, sample(), []string{policies})
	if err != nil {
		t.Fatal(err)
	}
	want := []Finding{
		{Rule: "inventory", Level: Warn, Message: "https://sqs.us-east-1.amazonaws.com/123456789012/jobs is outside eu-west-2", Resource: "aws/123456789012/us-east-1 aws_sqs_queue https://sqs.us-east-1.amazonaws.com/123456789012/jobs", Stage: StageInventory},
		{Rule: "owner-tag", Level: Deny, Message: "/subscriptions/s/resourceGroups/rg has no owner tag", Resource: "azurerm_resource_group /subscriptions/s/resourceGroups/rg", Stage: StageInventory},
		{Rule: "owner-tag", Level: Deny, Message: "scratch has no owner tag", Resource: "aws/123456789012/eu-west-2 aws_s3_bucket scratch", Stage: StageInventory},
	}
	slices.SortFunc(want, func(a, b Finding) int { return strings.Compare(a.Resource, b.Resource) })
	// The sqs queue is excluded: the policy's include test only gates the
	// owner rule, so it still gets the region warning.
	got, _ := json.MarshalIndent(findings, "", "  ")
	wantJSON, _ := json.MarshalIndent(want, "", "  ")
	if string(got) != string(wantJSON) {
		t.Errorf("got\n%s\nwant\n%s", got, wantJSON)
	}

	// A policy that calls a function the gate denies doesn't compile.
	denied := t.TempDir()
	if err := os.WriteFile(filepath.Join(denied, "p.rego"), []byte("package inventory\n\nimport rego.v1\n\ndeny contains sprintf(\"%v\", [x]) if {\n\tx := opa.runtime()\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(t.Context(), Conftest{Path: path}, sample(), []string{denied}); err == nil || !strings.Contains(err.Error(), "undefined function opa.runtime") {
		t.Errorf("a policy that calls opa.runtime: got %v, want it not to compile", err)
	}
}

// A policy written in another package, such as with a typo, runs no rule of
// the namespace: conftest passes, but the check fails instead of looking clean.
func TestConftestPolicyInAnotherPackageFails(t *testing.T) {
	path, err := exec.LookPath(gate.ConftestBinary)
	if err != nil {
		t.Skip("conftest isn't installed")
	}
	policies := t.TempDir()
	if err := os.WriteFile(filepath.Join(policies, "p.rego"), []byte("package invntory\n\nimport rego.v1\n\ndeny contains \"x\" if { input.resource.include }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err = Check(t.Context(), Conftest{Path: path}, sample(), []string{policies})
	if err == nil || !strings.Contains(err.Error(), "no rule in package inventory") {
		t.Errorf("got %v, want an error that no rule ran", err)
	}
}

// A policy's message can't carry control characters into the selection
// file or a terminal, and is cut to 1000 characters.
func TestParseReportCleansMessages(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", 1500)
	report, err := json.Marshal([]conftestResult{{
		Filename: inputFile(0), Namespace: Namespace, Successes: 1,
		Failures: []conftestEntry{
			{Msg: "a\x00b\x1b[31mred\x1b[0m\r\nc\td\x7fe"},
			{Msg: long},
			{Msg: strings.Repeat("x", 1000)},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	findings, err := parseReport(report, []string{"k"})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range findings {
		got[f.Message] = true
		for _, r := range f.Message {
			if r <= 0x1f || r == 0x7f {
				t.Errorf("message %q has the control character %U", f.Message, r)
			}
		}
	}
	if !got["ab[31mred[0mcde"] {
		t.Errorf("messages %v", got)
	}
	if !got[strings.Repeat("é", 1000)] || !got[strings.Repeat("x", 1000)] || len(got) != 3 {
		t.Errorf("the long messages weren't cut to 1000 characters: %d messages", len(got))
	}
}
