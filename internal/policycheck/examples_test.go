// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package policycheck

import (
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/gate"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// examples are the policies in examples/policies, one directory each.
var examples = []string{"tags", "region", "owner"}

func examplesDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(filepath.Join("..", "..", "examples", "policies"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

// Each example passes its own Rego tests.
func TestExamplePoliciesPassTheirOwnTests(t *testing.T) {
	path, err := exec.LookPath(gate.ConftestBinary)
	if err != nil {
		t.Skip("conftest isn't installed")
	}
	for _, name := range examples {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(examplesDir(t), name)
			out, err := exec.CommandContext(t.Context(), path, "verify", "--policy", dir, "--namespace", Namespace, "--no-color").CombinedOutput()
			if err != nil {
				t.Errorf("conftest verify %s: %v\n%s", dir, err, out)
			}
		})
	}
}

// The examples, run together over a selection file as discover --policy
// runs them, say what they enforce about its entries and leave the rest
// alone: an entry that is excluded, one whose tags are unread, and a
// global one.
func TestExamplePoliciesJudgeASelection(t *testing.T) {
	path, err := exec.LookPath(gate.ConftestBinary)
	if err != nil {
		t.Skip("conftest isn't installed")
	}
	const account = "aws/123456789012/"
	f := &selection.File{Version: selection.Version, Resources: []selection.Resource{
		{Type: "aws_s3_bucket", ID: "logs", Scope: account + "eu-west-2", Service: "s3", Tags: map[string]string{"env": "prod", "cost-centre": "1234", "owner": "platform"}, Include: true},
		{Type: "aws_s3_bucket", ID: "scratch", Scope: account + "us-east-1", Service: "s3", Include: true},
		{Type: "aws_iam_role", ID: "ci", Scope: account + "global", Service: "iam", Tags: map[string]string{"env": "dev", "team": "TBD", "cost-centre": "77"}, Include: true},
		{Type: "aws_vpc", ID: "vpc-1", Scope: account + "eu-west-2", Service: "query", Include: true},
		{Type: "aws_sqs_queue", ID: "jobs", Scope: account + "us-east-1", Service: "sqs", Include: false, Reason: "managed by CloudFormation stack app"},
	}}
	var policies []string
	for _, name := range examples {
		policies = append(policies, filepath.Join(examplesDir(t), name))
	}
	findings, err := Check(t.Context(), Conftest{Path: path}, f, policies)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, fi := range findings {
		got = append(got, fmt.Sprintf("%s %s %s: %s", fi.Level, fi.Rule, fi.Resource, fi.Message))
	}
	want := []string{
		"warn owner-placeholder aws/123456789012/global aws_iam_role ci: ci's owner is a placeholder",
		"deny approved-region aws/123456789012/us-east-1 aws_s3_bucket scratch: scratch is in us-east-1, which isn't an approved region",
		"deny owner-tag aws/123456789012/us-east-1 aws_s3_bucket scratch: scratch has no owner tag",
		"deny required-tag aws/123456789012/us-east-1 aws_s3_bucket scratch: scratch has no env tag",
		"warn wanted-tag aws/123456789012/us-east-1 aws_s3_bucket scratch: scratch has no cost-centre tag",
	}
	if !slices.Equal(got, want) {
		t.Errorf("got\n%q\nwant\n%q", got, want)
	}
}
