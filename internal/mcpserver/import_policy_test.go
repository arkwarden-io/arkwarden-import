// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package mcpserver

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/policycheck"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// The confirmation says what the selection file records of the policies'
// findings, and that this import is not stopped by them; a file no
// policies judged says nothing of them, and one edited since says its
// findings may be out of date.
func TestImportConfirmationSaysWhatThePoliciesFound(t *testing.T) {
	path := filepath.Join(t.TempDir(), "selection.yaml")
	f := &selection.File{Version: selection.Version, Resources: []selection.Resource{
		{Type: "aws_vpc", ID: "core", Scope: "aws/1/eu-west-2", Include: true},
		{Type: "aws_vpc", ID: "scratch", Scope: "aws/1/eu-west-2", Include: true},
		{Type: "aws_vpc", ID: "left", Scope: "aws/1/eu-west-2", Reason: "the default VPC"},
	}}
	in := ImportInput{Selection: "selection.yaml", Out: "out"}
	question := func() (string, *SelectionSummary) {
		t.Helper()
		if err := f.Save(path); err != nil {
			t.Fatal(err)
		}
		summary, err := summarize(path)
		if err != nil {
			t.Fatal(err)
		}
		return importMessage(in, summary, "your cloud"), summary
	}

	if text, summary := question(); strings.Contains(text, "polic") || summary.Policy != nil {
		t.Errorf("a file no policies judged: %q, %+v", text, summary.Policy)
	}

	inputs, err := policycheck.InputsDigest(f)
	if err != nil {
		t.Fatal(err)
	}
	policycheck.Apply(f, []policycheck.Finding{
		{Rule: "owner", Level: policycheck.Deny, Message: "no owner", Resource: "aws/1/eu-west-2 aws_vpc scratch", Stage: policycheck.StageInventory},
	}, selection.PolicyRun{Digest: "sha256:aa", Inputs: inputs, Engine: "conftest 1"})
	text, summary := question()
	for _, want := range []string{"records policy findings on 1 of its 2 selected resources (1 with a failure, 0 with warnings alone)", "recorded in the file, not verified", "This import doesn't check them or stop on them", "--policy-fail-on"} {
		if !strings.Contains(text, want) {
			t.Errorf("the question lacks %q:\n%s", want, text)
		}
	}
	if p := summary.Policy; p == nil || p.Selected != 2 || p.Breaking != 1 || p.Failures != 1 || p.Stale {
		t.Errorf("summary policy %+v", p)
	}
	if strings.Contains(text, "may be out of date") {
		t.Errorf("a file judged as it is says its findings are stale:\n%s", text)
	}

	// An entry edited after the judgement.
	f.Resources[1].Tags = map[string]string{"owner": "platform"}
	if text, summary := question(); !summary.Policy.Stale || !strings.Contains(text, "may be out of date") {
		t.Errorf("an edited entry: stale %v\n%s", summary.Policy.Stale, text)
	}

	// Recorded with nothing found: never said as the policies' finding nothing.
	f.Resources[1].Policy = nil
	policycheck.Apply(f, nil, selection.PolicyRun{Digest: "sha256:aa", Inputs: inputs, Engine: "conftest 1"})
	text, _ = question()
	for _, want := range []string{"records no policy findings on its 2 selected resources", "not verified", "doesn't say the policies found nothing"} {
		if !strings.Contains(text, want) {
			t.Errorf("nothing recorded: the question lacks %q:\n%s", want, text)
		}
	}
	for _, bad := range []string{"found nothing to report", "your policies found"} {
		if strings.Contains(text, bad) {
			t.Errorf("the question says %q on the file's word alone:\n%s", bad, text)
		}
	}
}
