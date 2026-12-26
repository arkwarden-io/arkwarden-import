// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package policycheck

import (
	"context"
	"slices"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// noRules stands for conftest with no rule in package inventory.
type noRules struct{}

func (noRules) Version(context.Context) (string, error) { return "conftest 1.0.0, OPA 2.0.0", nil }

func (noRules) Run(context.Context, Request) ([]byte, error) { return []byte("[]"), nil }

// A finding on generated configuration goes on the entry of its resource:
// the one of its scope, else the one entry of its account, as for a global
// resource a regional call listed.
func TestPreview(t *testing.T) {
	t.Parallel()
	f := &selection.File{Version: selection.Version, Resources: []selection.Resource{
		{Type: "aws_sqs_queue", ID: "orders", Scope: "aws/1/eu-west-2", Include: true},
		{Type: "aws_sqs_queue", ID: "orders", Scope: "aws/2/eu-west-2", Include: true},
		{Type: "aws_iam_role", ID: "app", Scope: "aws/1/global", Include: true},
	}}
	found := []report.Finding{
		{Type: "aws_sqs_queue", ID: "orders", Scope: "aws/1/eu-west-2", Rule: "main", Severity: "failure", Message: "not\x1b encrypted"},
		{Type: "aws_sqs_queue", ID: "orders", Scope: "aws/1/eu-west-2", Rule: "main", Severity: "failure", Message: "not encrypted"},
		{Type: "aws_iam_role", ID: "app", Scope: "aws/1/eu-west-2", Rule: "iam", Severity: "warning", Message: "broad"},
		{Type: "aws_s3_bucket_versioning", ID: "logs", Scope: "aws/1/eu-west-2", Rule: "main", Severity: "failure", Message: "off"},
		{Rule: "main", Severity: "warning", Message: "no backend"},
	}
	unmatched, err := Preview(t.Context(), noRules{}, f, []string{examplesDir(t)}, found)
	if err != nil {
		t.Fatal(err)
	}
	if len(unmatched) != 2 {
		t.Errorf("unmatched %+v", unmatched)
	}
	if f.Policy == nil || f.Policy.Engine != "conftest 1.0.0, OPA 2.0.0" {
		t.Errorf("header %+v", f.Policy)
	}
	for i, want := range [][]selection.PolicyFinding{
		{{Rule: "main", Level: "deny", Message: "not encrypted", Stage: StageGenerated}},
		nil,
		{{Rule: "iam", Level: "warn", Message: "broad", Stage: StageGenerated}},
	} {
		if !slices.Equal(f.Resources[i].Policy, want) {
			t.Errorf("entry %d: %+v, want %+v", i, f.Resources[i].Policy, want)
		}
	}
}
