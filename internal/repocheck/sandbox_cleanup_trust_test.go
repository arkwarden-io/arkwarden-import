// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package repocheck

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
)

// parseTerraform parses one of the repository's Terraform files and
// returns its body with a function that gives the source text of an
// expression.
func parseTerraform(t *testing.T, path string) (*hclsyntax.Body, func(hclsyntax.Expression) string) {
	t.Helper()
	content, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	file, diags := hclsyntax.ParseConfig(content, path, hcl.InitialPos)
	if diags.HasErrors() {
		t.Fatalf("%s: %v", path, diags)
	}
	text := func(expr hclsyntax.Expression) string {
		r := expr.Range()
		return string(content[r.Start.Byte:r.End.Byte])
	}
	return file.Body.(*hclsyntax.Body), text
}

func blocksOf(body *hclsyntax.Body, typ string, labels ...string) []*hclsyntax.Block {
	var found []*hclsyntax.Block
next:
	for _, b := range body.Blocks {
		if b.Type != typ || len(b.Labels) != len(labels) {
			continue
		}
		for i, l := range labels {
			if b.Labels[i] != l {
				continue next
			}
		}
		found = append(found, b)
	}
	return found
}

// No one approves the sandbox-cleanup environment's jobs, so the AWS role
// must not trust its subject on that alone: a statement that does must also
// require the token's ref and the clean-up workflow, and the subject of the
// approved sandbox environment must not share its statement.
func TestSandboxCleanupTrustOnAWSNamesTheRefAndTheWorkflow(t *testing.T) {
	body, text := parseTerraform(t, "e2e/testdata/sandbox/aws-bootstrap/main.tf")
	documents := blocksOf(body, "data", "aws_iam_policy_document", "fixture_trust")
	if len(documents) != 1 {
		t.Fatalf("want one fixture_trust policy document, found %d", len(documents))
	}
	var cleanup int
	for _, statement := range blocksOf(documents[0].Body, "statement") {
		conditions := map[string]string{}
		for _, c := range blocksOf(statement.Body, "condition") {
			variable := text(c.Body.Attributes["variable"].Expr)
			conditions[variable] = text(c.Body.Attributes["values"].Expr)
		}
		var sub string
		for variable, values := range conditions {
			if strings.HasSuffix(variable, `:sub"`) {
				sub = values
			}
		}
		if strings.Contains(sub, "github_cleanup_subject") {
			cleanup++
			if strings.Contains(sub, "github_subject") {
				t.Errorf("the sandbox and sandbox-cleanup subjects share a statement, so the cleanup's extra conditions would bind both: %s", sub)
			}
			var ref, workflow bool
			for variable, values := range conditions {
				ref = ref || (strings.HasSuffix(variable, `:ref"`) && strings.Contains(values, "cleanup_ref"))
				workflow = workflow || (strings.HasSuffix(variable, `:job_workflow_ref"`) && strings.Contains(values, "cleanup_workflow"))
			}
			if !ref || !workflow {
				t.Errorf("the statement that trusts sandbox-cleanup must also require the token's ref and job_workflow_ref (ref %v, workflow %v)", ref, workflow)
			}
		}
	}
	if cleanup != 1 {
		t.Errorf("want one statement that trusts the sandbox-cleanup subject, found %d", cleanup)
	}
}

// The Google Cloud provider's condition must not accept the cleanup
// environment's tokens on the environment's name alone.
func TestSandboxCleanupTrustOnGoogleNamesTheRefAndTheWorkflow(t *testing.T) {
	body, text := parseTerraform(t, "e2e/testdata/sandbox/google-bootstrap/main.tf")
	providers := blocksOf(body, "resource", "google_iam_workload_identity_pool_provider", "github")
	if len(providers) != 1 {
		t.Fatalf("want one github provider, found %d", len(providers))
	}
	condition := text(providers[0].Body.Attributes["attribute_condition"].Expr)
	for _, want := range []string{"sandbox-cleanup", "assertion.ref ==", "assertion.job_workflow_ref ==", "assertion.repository_id", "assertion.repository_owner_id"} {
		if !strings.Contains(condition, want) {
			t.Errorf("the attribute condition lacks %q:\n%s", want, condition)
		}
	}
	if strings.Contains(condition, "in ['sandbox', 'sandbox-cleanup']") {
		t.Errorf("the attribute condition accepts the cleanup environment by name alone:\n%s", condition)
	}
	// The cleanup environment's name must only appear inside the group that
	// also names the ref and the workflow.
	start := strings.Index(condition, "'sandbox-cleanup'")
	if start < 0 {
		t.Fatalf("the attribute condition does not name the cleanup environment:\n%s", condition)
	}
	group := condition[start:]
	if !strings.Contains(group, "assertion.ref ==") || !strings.Contains(group, "assertion.job_workflow_ref ==") {
		t.Errorf("the ref and the workflow must be required together with the cleanup environment:\n%s", condition)
	}
}
