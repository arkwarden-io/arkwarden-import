// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

const estateSelectionFile = `version: 1
defaults:
  include: true
resources:
  - type: aws_iam_role
    id: deploy
    scope: aws/123456789012/global
    service: iam
    include: true
  - type: aws_s3_bucket
    id: acme-data
    scope: aws/123456789012/eu-west-2
    service: s3
    include: true
  - type: aws_s3_bucket
    id: acme-state
    scope: aws/123456789012/eu-west-2
    service: s3
    include: false
    reason: already managed by Terraform (prod.tfstate)
`

func runEstate(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := newEstateCmd()
	var stdout bytes.Buffer
	cmd.SetOut(&stdout)
	cmd.SetErr(&bytes.Buffer{})
	cmd.SetArgs(args)
	err := cmd.Execute()
	return stdout.String(), err
}

// writeEstate writes the output directory of a discover run: the selection
// file, and an inventory that holds a record with a secret attribute.
func writeEstate(t *testing.T) string {
	t.Helper()
	out := t.TempDir()
	if err := os.WriteFile(filepath.Join(out, "selection.yaml"), []byte(estateSelectionFile), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(out, ".arkwarden-import", "inventory")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	inventory := `{"version": 2, "provider": "aws", "scope": "aws/123456789012/eu-west-2", "services": ["iam", "s3"],
		"records": [{"service": "s3", "type": "aws_s3_bucket", "id": "acme-data", "attributes": {"master_password": "hunter2-attribute"}}]}`
	if err := os.WriteFile(filepath.Join(dir, "aws-0123456789abcdef.json"), []byte(inventory), 0o600); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestEstateCommand(t *testing.T) {
	out := writeEstate(t)

	stdout, err := runEstate(t, out)
	if err != nil || !strings.HasPrefix(stdout, "# Unmanaged estate\n") || !strings.Contains(stdout, "`aws_iam_role`") {
		t.Fatalf("markdown: %v\n%s", err, stdout)
	}
	if strings.Contains(stdout, "hunter2-attribute") {
		t.Errorf("an attribute of the inventory is in the output:\n%s", stdout)
	}

	stdout, err = runEstate(t, "--out", out, "--format", "json", "--top", "1", "--scope", "aws/123456789012/*")
	var doc struct {
		SchemaVersion int `json:"schema_version"`
		Totals        struct{ Listed, Managed, Unmanaged int }
		Scopes        []struct {
			Scope   string
			Listing struct{ Status string }
		}
		Ranking []struct {
			Rank int
			Type string
		}
	}
	if err != nil || json.Unmarshal([]byte(stdout), &doc) != nil {
		t.Fatalf("json: %v\n%s", err, stdout)
	}
	if doc.SchemaVersion != 1 || doc.Totals.Listed != 3 || doc.Totals.Managed != 1 || doc.Totals.Unmanaged != 2 || len(doc.Ranking) != 1 || doc.Ranking[0].Type != "aws_iam_role" {
		t.Errorf("document = %+v", doc)
	}
	// With the AWS provider compiled in, the inventory is read against what
	// it lists: the regional scope was not listed in full (it ran no kms).
	if len(doc.Scopes) != 2 {
		t.Fatalf("scopes = %+v", doc.Scopes)
	}
	if got := doc.Scopes[0].Listing.Status; got != "partial" {
		t.Errorf("listing of %s is %s, want partial", doc.Scopes[0].Scope, got)
	}

	// --top 0 keeps all.
	stdout, err = runEstate(t, out, "--format", "json", "--top", "0")
	if err != nil || strings.Count(stdout, `"rank"`) != 2 {
		t.Errorf("--top 0: %v\n%s", err, stdout)
	}
}

func TestEstateSelectionFile(t *testing.T) {
	out := writeEstate(t)
	moved := filepath.Join(t.TempDir(), "mine.yaml")
	if err := os.Rename(filepath.Join(out, "selection.yaml"), moved); err != nil {
		t.Fatal(err)
	}
	if _, err := runEstate(t, out); err == nil || !strings.Contains(err.Error(), "no selection file") {
		t.Errorf("without a selection file: %v", err)
	}
	if stdout, err := runEstate(t, out, "--selection", moved); err != nil || !strings.Contains(stdout, "Unmanaged estate") {
		t.Errorf("--selection: %v\n%s", err, stdout)
	}
	if _, err := runEstate(t, out, "--selection", filepath.Join(t.TempDir(), "none.yaml")); err == nil {
		t.Error("a selection file that isn't there")
	}
}

// The selection file of the current directory is the fallback only when no
// output directory was given: with one named, a file there is not its.
func TestEstateSelectionFileInTheCurrentDirectory(t *testing.T) {
	out := writeEstate(t)
	cwd := t.TempDir()
	if err := os.Rename(filepath.Join(out, "selection.yaml"), filepath.Join(cwd, "selection.yaml")); err != nil {
		t.Fatal(err)
	}
	t.Chdir(cwd)
	for name, args := range map[string][]string{"an argument": {out}, "--out": {"--out", out}} {
		if _, err := runEstate(t, args...); err == nil || !strings.Contains(err.Error(), "no selection file") || strings.Contains(err.Error(), " and selection.yaml") {
			t.Errorf("%s: a named output directory read the current directory's file: %v", name, err)
		}
	}
	// No output directory: the default one has none, so the current directory's.
	if stdout, err := runEstate(t); err != nil || !strings.Contains(stdout, "Unmanaged estate") {
		t.Errorf("no output directory: %v\n%s", err, stdout)
	}
}

// A scope that matches none is an error, not an empty estate, and it names
// the scopes there are.
func TestEstateUnmatchedScope(t *testing.T) {
	out := writeEstate(t)
	_, err := runEstate(t, out, "--scope", "azure/*")
	if err == nil || report.ExitCode(err) != report.ExitCouldNotRun {
		t.Fatalf("an unmatched scope: %v, exit code %d", err, report.ExitCode(err))
	}
	for _, want := range []string{`"azure/*"`, "aws/123456789012/eu-west-2", "aws/123456789012/global"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q lacks %s", err, want)
		}
	}
	// Another that does match doesn't make up for it.
	if _, err := runEstate(t, out, "--scope", "aws/*,azure/*"); err == nil {
		t.Error("one pattern of two matched none")
	}
	if _, err := runEstate(t, out, "--scope", "aws/123456789012/*"); err != nil {
		t.Errorf("a scope that matches: %v", err)
	}
}

func TestEstateRejectsBadFlags(t *testing.T) {
	out := writeEstate(t)
	for name, args := range map[string][]string{
		"a format":                  {out, "--format", "yaml"},
		"a negative top":            {out, "--top", "-1"},
		"two different directories": {out, "--out", t.TempDir()},
	} {
		if _, err := runEstate(t, args...); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// An inventory names its provider as Terraform does, which isn't always the
// name of its command: azurerm is azure's.
func TestEstateProvider(t *testing.T) {
	for name, command := range map[string]string{"aws": "aws", "azurerm": "azure", "google": "google"} {
		if providers.New(command) == nil {
			continue // built without it
		}
		info := estateProvider(name)
		if info == nil || len(info.Services) == 0 || len(info.Types) == 0 || len(info.ServiceOf) == 0 {
			t.Errorf("estateProvider(%s) = %+v", name, info)
		}
	}
	if estateProvider("nothing") != nil {
		t.Error("a provider no build has")
	}
}
