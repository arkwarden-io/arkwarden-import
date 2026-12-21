// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// accountsOf returns the cloud_accounts of a document, as a list of
// provider/id pairs.
func accountsOf(t *testing.T, content []byte) []cloudAccount {
	t.Helper()
	var doc struct {
		CloudAccounts []cloudAccount `json:"cloud_accounts"`
	}
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.CloudAccounts
}

func wantAccounts(t *testing.T, what string, got []cloudAccount, want ...cloudAccount) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("%s: accounts %v, want %v", what, got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("%s: accounts %v, want %v", what, got, want)
			return
		}
	}
}

// Every document that is about a run says which cloud accounts it is about,
// so a control plane can hold them to the plan's limit on cloud accounts.
func TestRunGateAndDriftNameTheirCloudAccounts(t *testing.T) {
	t.Parallel()
	aws := cloudAccount{Provider: "AWS", AccountUID: "123456789012"}

	// An import: the accounts of its scopes, which are those of its inventory.
	out := writeOut(t)
	wantAccounts(t, "import run", accountsOf(t, build(t, Options{Out: out, Document: DocRun})), aws)
	wantAccounts(t, "import gate", accountsOf(t, build(t, Options{Out: out, Document: DocGate})), aws)

	// A drift check: the accounts of the roots it checked, whether or not
	// each could be checked.
	drift := writeDrift(t)
	wantAccounts(t, "drift run", accountsOf(t, build(t, Options{Out: drift, Document: DocRun})), aws)
	wantAccounts(t, "drift summary", accountsOf(t, build(t, Options{Out: drift, Document: DocDriftSummary})), aws)

	// A discover run and a verify run: the accounts of what was listed, and of
	// the roots checked.
	wantAccounts(t, "discover run", accountsOf(t, build(t, Options{Out: writeDiscovered(t), Document: DocRun, Command: CommandDiscover})), aws)
	verified := writeVerifyFile(t, []map[string]any{
		verifiedRoot("aws/222222222222/eu-west-1", passedChecks()...),
		verifiedRoot("aws/111111111111/eu-west-1", passedChecks()...),
		verifiedRoot("aws/111111111111/us-east-1", passedChecks()...),
		verifiedRoot("envs/prod/azure/00000000-0000-0000-0000-000000000001/westeurope", passedChecks()...),
		verifiedRoot("envs/prod/google/my-project/europe-west2", passedChecks()...),
	})
	want := []cloudAccount{
		{Provider: "AWS", AccountUID: "111111111111"},
		{Provider: "AWS", AccountUID: "222222222222"},
		{Provider: "Azure", AccountUID: "00000000-0000-0000-0000-000000000001"},
		{Provider: "GCP", AccountUID: "my-project"},
	}
	wantAccounts(t, "verify run", accountsOf(t, build(t, Options{Out: verified, Document: DocRun, Command: CommandVerify})), want...)
	wantAccounts(t, "verify gate", accountsOf(t, build(t, Options{Out: verified, Document: DocGate, Command: CommandVerify})), want...)
}

// A document that would name no account is not written: the control plane
// refuses one, so nothing is sent that it would have to.
func TestADocumentOfNoCloudAccountIsNotWritten(t *testing.T) {
	t.Parallel()
	// Roots whose paths are no cloud's, and no report that says whose they are.
	out := writeVerifyFile(t, []map[string]any{verifiedRoot("modules/network", passedChecks()...)})
	for _, document := range []string{DocRun, DocGate} {
		if _, err := Build(Options{Out: out, Document: document, Command: CommandVerify, Now: fixedNow}); !errors.Is(err, errNoAccount) {
			t.Errorf("verify %s of a root no account is named by: %v", document, err)
		}
	}
	// An import whose report lists no scope that names an account.
	empty := t.TempDir()
	r := &report.Report{}
	r.Tool = report.Component{Name: "arkwarden-import", Version: "v0.1.0"}
	r.Engine = report.Component{Name: "terraform", Version: "1.17.0"}
	r.Provider = report.Provider{Source: "hashicorp/aws"}
	r.Finish(nil, nil, false)
	if err := r.WriteFiles(empty); err != nil {
		t.Fatal(err)
	}
	for _, document := range []string{DocRun, DocGate} {
		if _, err := Build(Options{Out: empty, Document: document, Now: fixedNow}); !errors.Is(err, errNoAccount) {
			t.Errorf("%s of an import that names no account: %v", document, err)
		}
	}
}

// Where the import's report says which scope a root is of, that is the account,
// whatever the root's path is called.
func TestRootsTakeTheirAccountFromTheReportWhereItNamesTheScope(t *testing.T) {
	t.Parallel()
	out := writeOut(t) // its report names aws/123456789012/eu-west-2 for the root of that path
	d := &report.Drift{Roots: []report.DriftRoot{{Path: "aws/123456789012/eu-west-2"}}}
	d.Finish()
	if err := d.WriteFiles(out); err != nil {
		t.Fatal(err)
	}
	// A root renamed by hand in the report's directories.
	content, err := os.ReadFile(filepath.Join(out, report.Dir, reportFile))
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatal(err)
	}
	dirs, _ := doc["directories"].([]any)
	dirs[0].(map[string]any)["path"] = "stacks/network"
	dirs[0].(map[string]any)["scope"] = "aws/999999999999/eu-west-2"
	renamed, _ := json.Marshal(doc)
	if err := os.WriteFile(filepath.Join(out, report.Dir, reportFile), renamed, 0o644); err != nil {
		t.Fatal(err)
	}
	accounts, err := rootAccounts(out, []string{"stacks/network"})
	if err != nil {
		t.Fatal(err)
	}
	wantAccounts(t, "renamed root", accounts, cloudAccount{Provider: "AWS", AccountUID: "999999999999"})
}
