// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// withFindings adds findings to the report of the output directory out.
func withFindings(t *testing.T, out string, findings []report.Finding) {
	t.Helper()
	path := filepath.Join(out, report.Dir, reportFile)
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var r map[string]any
	if err := json.Unmarshal(content, &r); err != nil {
		t.Fatal(err)
	}
	r["findings"] = findings
	changed, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, changed, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestInventoryCountsFindingsOfEachResource(t *testing.T) {
	t.Parallel()
	out := writeOut(t)
	withFindings(t, out, []report.Finding{
		{Root: "aws/123456789012/eu-west-2", Address: "aws_s3_bucket.logs", Type: "aws_s3_bucket", ID: "logs-bucket", Scope: scope,
			Scanner: "trivy", Rule: "AVD-AWS-0086", Severity: "HIGH", Location: "main.tf:3", Message: "bucket holds " + secretAttribute},
		{Root: "aws/123456789012/eu-west-2", Address: "aws_s3_bucket.logs", Type: "aws_s3_bucket", ID: "logs-bucket", Scope: scope,
			Scanner: "trivy", Rule: "AVD-AWS-0087", Severity: "HIGH"},
		{Root: "aws/123456789012/eu-west-2", Address: "aws_s3_bucket.logs", Type: "aws_s3_bucket", ID: "logs-bucket", Scope: scope,
			Scanner: "checkov", Rule: "bucket has a space", Severity: "Medium"},
		{Root: "aws/123456789012/eu-west-2", Address: "aws_s3_bucket.logs", Type: "aws_s3_bucket", ID: "logs-bucket", Scope: scope,
			Scanner: "policy", Rule: "AVD-AWS-0086"},
		// About a root, not a resource.
		{Root: "aws/123456789012/eu-west-2", Scanner: "tflint", Rule: "terraform_required_version", Severity: "warning"},
	})
	content := build(t, Options{Out: out, Document: DocInventory})
	doc := decodeInventory(t, content)
	counted := 0
	for _, res := range doc.Resources {
		if res.ID != "logs-bucket" {
			if res.Findings != nil {
				t.Errorf("%s has findings: %+v", res.ID, res.Findings)
			}
			continue
		}
		counted++
		want := &resourceFindings{
			Total:      4,
			BySeverity: map[string]int{"high": 2, "medium": 1, "unknown": 1},
			ByRule:     map[string]int{"AVD-AWS-0086": 2, "AVD-AWS-0087": 1, "other": 1},
		}
		if !reflect.DeepEqual(res.Findings, want) {
			t.Errorf("findings %+v, want %+v", res.Findings, want)
		}
	}
	if counted != 1 {
		t.Fatalf("%d buckets", counted)
	}
	// Counts only: nothing a scanner said.
	for _, leak := range []string{secretAttribute, "main.tf:3", "bucket holds", "trivy"} {
		if strings.Contains(string(content), leak) {
			t.Errorf("%q is in the inventory", leak)
		}
	}
}

func TestInventoryFindingsFollowHashedIDs(t *testing.T) {
	t.Parallel()
	out := writeOut(t)
	withFindings(t, out, []report.Finding{{Type: "aws_s3_bucket", ID: "logs-bucket", Scope: scope, Scanner: "trivy", Rule: "R1", Severity: "low"}})
	doc := decodeInventory(t, build(t, Options{Out: out, Document: DocInventory, HashKey: []byte(strings.Repeat("k", 32))}))
	n := 0
	for _, res := range doc.Resources {
		if res.Findings != nil {
			n++
			if res.ID == "logs-bucket" || res.Findings.Total != 1 {
				t.Errorf("%+v", res)
			}
		}
	}
	if n != 1 {
		t.Errorf("%d resources with findings, want 1", n)
	}
}
