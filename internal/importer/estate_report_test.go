// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	"github.com/arkwarden-io/arkwarden-import/internal/estate"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
	"github.com/arkwarden-io/arkwarden-import/schemas"
)

const estateScope = "aws/1/eu-west-2"

// estateListing is what a discover run lists for these tests, each resource
// of a type of another tier, one the cloud manages itself, and one a
// Terraform state manages.
func estateListing() []selection.Resource {
	return []selection.Resource{
		{Type: "aws_cloudwatch_log_group", ID: "logs", Scope: estateScope, Include: true},
		{Type: "aws_sqs_queue", ID: "orders", Scope: estateScope, Include: true},
		{Type: "aws_s3_bucket", ID: "data", Scope: estateScope, Include: true},
		{Type: "aws_iam_role", ID: "deploy", Scope: estateScope, Include: true},
		{Type: "aws_s3_bucket", ID: "state", Scope: estateScope, Reason: report.TerraformPrefix + " (prod.tfstate)"},
		{Type: "aws_vpc", ID: "vpc-default", Scope: estateScope, Reason: "default VPC"},
	}
}

// estateReport is the Options.EstateReport the command sets, with the real
// estate package.
func estateReport(selectionPath, out string) (EstateView, error) {
	in, err := estate.Load(selectionPath, out)
	if err != nil {
		return nil, err
	}
	return estate.Build(in, estate.Options{Top: estate.DefaultTop}), nil
}

func discoverWithReport(t *testing.T, format string) (string, *Run) {
	t.Helper()
	var out bytes.Buffer
	run := NewRun()
	run.used = true
	run.options = Options{
		Mode: ModeDiscover, Out: filepath.Join(t.TempDir(), "out"), Selection: filepath.Join(t.TempDir(), "selection.yaml"),
		Format: format, Stdout: &out, Report: true, EstateReport: estateReport,
	}
	run.listed = estateListing()
	if err := run.finish(nil); err != nil {
		t.Fatal(err)
	}
	return out.String(), run
}

// discover --report prints, after the selection file is written, the view
// estate prints of it.
func TestDiscoverReportPrintsTheEstate(t *testing.T) {
	text, run := discoverWithReport(t, FormatText)
	want, err := estateReport(run.options.Selection, run.options.Out)
	if err != nil {
		t.Fatal(err)
	}
	if text != want.Markdown() || !strings.HasPrefix(text, "# Unmanaged estate\n") {
		t.Errorf("printed:\n%s\nwant:\n%s", text, want.Markdown())
	}
	if !strings.Contains(text, "Terraform manages 1, another tool manages 0, and nothing manages 4") {
		t.Errorf("counts:\n%s", text)
	}
	if run.SelectionToPick() == "" {
		t.Error("the picker is for text, after the report")
	}
}

// With JSON, the summary of discover has the estate under its own key, which
// is the document estate --format json prints, and its other keys stay.
func TestDiscoverReportJSONHasTheEstate(t *testing.T) {
	text, run := discoverWithReport(t, FormatJSON)
	var got struct {
		report.Discovery
		Estate json.RawMessage `json:"estate"`
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("%v:\n%s", err, text)
	}
	if got.Listed != 6 || got.Selection != run.options.Selection {
		t.Errorf("summary: %s", text)
	}
	view, err := estateReport(run.options.Selection, run.options.Out)
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := view.(*estate.Report).Write(&want, estate.FormatJSON); err != nil {
		t.Fatal(err)
	}
	var a, b any
	if json.Unmarshal(got.Estate, &a) != nil || json.Unmarshal(want.Bytes(), &b) != nil || !reflect.DeepEqual(a, b) {
		t.Errorf("estate %s\nwant %s", got.Estate, want.String())
	}
	if run.SelectionToPick() != "" {
		t.Error("the picker would draw over the summary")
	}
}

// Without --report the output is as it was.
func TestDiscoverWithoutReportHasNoEstate(t *testing.T) {
	var out bytes.Buffer
	run := NewRun()
	run.used = true
	run.options = Options{Mode: ModeDiscover, Selection: filepath.Join(t.TempDir(), "selection.yaml"), Format: FormatJSON, Stdout: &out, EstateReport: estateReport}
	run.listed = estateListing()
	if err := run.finish(nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), `"estate":`) {
		t.Errorf("the summary has an estate:\n%s", out.String())
	}
}

func TestCheckReport(t *testing.T) {
	for name, tc := range map[string]struct {
		options Options
		want    string
	}{
		"off":              {Options{Mode: ModeAll}, ""},
		"discover":         {Options{Mode: ModeDiscover, Report: true, EstateReport: estateReport}, ""},
		"an import":        {Options{Mode: ModeAll, Report: true, EstateReport: estateReport}, "--report is for discover"},
		"no way to report": {Options{Mode: ModeDiscover, Report: true}, "can't make the estate ranking"},
	} {
		err := checkModes(tc.options)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: %v, want %q", name, err, tc.want)
		}
	}
}

// estate --select-top, then import --selection, imports exactly the
// resources it picked: of what discover listed, nothing else, not what a
// state or the cloud manages, and not what ranks lower.
func TestEstateSelectionRoundTrip(t *testing.T) {
	_, run := discoverWithReport(t, FormatText)
	in, err := estate.Load(run.options.Selection, run.options.Out)
	if err != nil {
		t.Fatal(err)
	}
	picked := estate.Build(in, estate.Options{Top: 2}).Selection()
	file := filepath.Join(t.TempDir(), "picked.yaml")
	if err := picked.Save(file); err != nil {
		t.Fatal(err)
	}

	f, err := selection.Load(file)
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string][]harvest.Resource{"all": {
		harvest.RecordBare("logs", "logs", "aws_cloudwatch_log_group", "aws"),
		harvest.RecordBare("orders", "orders", "aws_sqs_queue", "aws"),
		harvest.RecordBare("data", "data", "aws_s3_bucket", "aws"),
		harvest.RecordBare("deploy", "deploy", "aws_iam_role", "aws"),
		harvest.RecordBare("state", "state", "aws_s3_bucket", "aws"),
		harvest.RecordBare("vpc-default", "vpc-default", "aws_vpc", "aws"),
	}}
	l := listing{resources: listed}
	selected, left := NewRun().selectResources(l, sourcesOf(t, l, defaultsForSelection), f, estateScope, "", importIDForSelection)
	// Of the same type, "data" is in and "state" is not: only the entry
	// that names a resource brings it in.
	if want := []string{"data", "deploy"}; !reflect.DeepEqual(selectedIDs(selected), want) {
		t.Errorf("imports %v, want %v", selectedIDs(selected), want)
	}
	if len(left) != 4 {
		t.Errorf("leaves out %d resources, want 4", len(left))
	}
}

// The estate object of the JSON summary is the document the estate schema
// describes.
func TestDiscoverReportEstateMatchesItsSchema(t *testing.T) {
	text, _ := discoverWithReport(t, FormatJSON)
	var got struct {
		Estate json.RawMessage `json:"estate"`
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil || len(got.Estate) == 0 {
		t.Fatalf("%v:\n%s", err, text)
	}
	content, err := schemas.FS.ReadFile("estate-v1.schema.json")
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
	var doc any
	if err := json.Unmarshal(got.Estate, &doc); err != nil {
		t.Fatal(err)
	}
	if err := resolved.Validate(doc); err != nil {
		t.Errorf("the estate of --report does not match %s: %v\n%s", "estate-v1.schema.json", err, got.Estate)
	}
}
