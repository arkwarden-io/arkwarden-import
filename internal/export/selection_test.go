// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/version"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// managersGolden is the OCSF inventory of a discover run whose selection file
// gives each kind of manager. To rewrite it after an intended change, run
// make golden PKG=./internal/export, and review the diff.
const managersGolden = "testdata/ocsf_discover_managers.golden.json"

// managersInventory is what the discover run of the golden saved: one
// resource of each kind of manager, and the two the selection says nothing
// of.
var managersInventory = []map[string]any{
	{"service": "vpc", "provider": "aws", "type": "aws_vpc", "id": "vpc-state", "name": "state"},
	{"service": "vpc", "provider": "aws", "type": "aws_vpc", "id": "vpc-tag", "name": "tag"},
	{"service": "vpc", "provider": "aws", "type": "aws_vpc", "id": "vpc-stack", "name": "stack"},
	{"service": "vpc", "provider": "aws", "type": "aws_vpc", "id": "vpc-default", "name": "default"},
	{"service": "vpc", "provider": "aws", "type": "aws_vpc", "id": "vpc-hand", "name": "hand"},
	{"service": "vpc", "provider": "aws", "type": "aws_vpc", "id": "vpc-neglected", "name": "neglected"},
	{"service": "s3", "provider": "aws", "type": "aws_s3_bucket", "id": "pulumi-bucket", "name": "pulumi"},
	{"service": "s3", "provider": "aws", "type": "aws_s3_bucket", "id": "new-bucket", "name": "new"},
}

// managersSelection is the selection file of that run, as discover writes
// it: a reason for each resource the default rules leave out, and none for
// vpc-neglected, which they include. new-bucket is not in it, as a resource
// created since is not. The state's entry has no scope, as one written
// before discover recorded scopes has none.
const managersSelection = `version: 1
defaults:
  include: true
resources:
  - type: aws_vpc
    id: vpc-state
    name: state
    include: false
    reason: already managed by Terraform (prod.tfstate)
  - type: aws_vpc
    id: vpc-tag
    scope: aws/123456789012/eu-west-2
    include: false
    reason: 'already managed by Terraform (per its tag terraform-managed=true; state not read)'
  - type: aws_vpc
    id: vpc-stack
    scope: aws/123456789012/eu-west-2
    include: false
    reason: managed by CloudFormation (stack network)
  - type: aws_vpc
    id: vpc-default
    scope: aws/123456789012/eu-west-2
    include: false
    reason: default VPC, which AWS creates in every region
  - type: aws_vpc
    id: vpc-hand
    scope: aws/123456789012/eu-west-2
    include: false
    reason: excluded in the selection file
  - type: aws_vpc
    id: vpc-neglected
    scope: aws/123456789012/eu-west-2
    include: true
  - type: aws_s3_bucket
    id: pulumi-bucket
    scope: aws/123456789012/eu-west-2
    include: true
    reason: managed by Pulumi (per its tag ManagedBy=pulumi)
`

// writeManagers writes the output directory of that discover run, with the
// selection file in it if selection isn't empty.
func writeManagers(t *testing.T, selection string) string {
	t.Helper()
	out := t.TempDir()
	inv := map[string]any{"version": 2, "provider": "aws", "scope": scope, "services": []string{"s3", "vpc"}, "records": managersInventory}
	content, err := json.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(out, inventoryDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "aws-0123456789abcdef.json"), content, 0o600); err != nil {
		t.Fatal(err)
	}
	if selection != "" {
		if err := os.WriteFile(filepath.Join(out, "selection.yaml"), []byte(selection), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// labelsByName returns the labels of each event's resource, by the resource's
// name (the IDs are in the golden).
func labelsByName(t *testing.T, content []byte) map[string][]string {
	t.Helper()
	var doc ocsfDoc
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, e := range doc.Events {
		got[e.Resources[0].Name] = e.Resources[0].Labels
	}
	return got
}

func TestGoldenOCSFInventoryOfDiscoverManagers(t *testing.T) {
	t.Parallel()
	out := writeManagers(t, managersSelection)
	content := build(t, Options{Out: out, Document: DocOCSFInventory, Command: CommandDiscover, SelectionFile: filepath.Join(out, "selection.yaml")})

	want := map[string][]string{
		"state":     {"status:managed", "status_basis:state", "owner:terraform_state"},
		"tag":       {"status:managed", "status_basis:tag", "owner:terraform_tag"},
		"stack":     {"status:other_iac", "status_basis:tag", "owner:cloudformation"},
		"pulumi":    {"status:other_iac", "status_basis:tag", "owner:other_tool"},
		"default":   {"status:unmanaged", "status_basis:none", "owner:cloud"},
		"hand":      {"status:unmanaged", "status_basis:none", "owner:selection"},
		"neglected": {"status:unmanaged", "status_basis:none"},
		"new":       {"status:unmanaged", "status_basis:none"},
	}
	got := labelsByName(t, content)
	for name, labels := range want {
		if !slices.Equal(got[name], labels) {
			t.Errorf("%s: labels %v, want %v", name, got[name], labels)
		}
	}
	if len(got) != len(want) {
		t.Errorf("%d resources, want %d", len(got), len(want))
	}

	// The whole document, as the Action uploads it, with the tool's version
	// made a constant: a release changes it.
	content = []byte(strings.ReplaceAll(string(content), `"version": "`+version.Version+`"`, `"version": "TOOL"`))
	golden := managersGolden
	if *update {
		if err := os.WriteFile(golden, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wantBytes, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != string(wantBytes) {
		t.Errorf("the OCSF inventory differs from %s (make golden PKG=./internal/export):\n%s", golden, content)
	}
}

func TestOCSFInventoryOfDiscoverWithoutASelection(t *testing.T) {
	t.Parallel()
	out := writeManagers(t, "")
	for name, labels := range labelsByName(t, build(t, Options{Out: out, Document: DocOCSFInventory, Command: CommandDiscover})) {
		if !slices.Equal(labels, []string{"status:unmanaged", "status_basis:none"}) {
			t.Errorf("%s: labels %v, want it unmanaged with no basis", name, labels)
		}
	}
}

func TestSelectionFileIsRefused(t *testing.T) {
	t.Parallel()
	out := writeManagers(t, managersSelection)
	if _, err := Build(Options{Out: out, Document: DocOCSFInventory, Command: CommandDiscover, SelectionFile: filepath.Join(out, "missing.yaml")}); err == nil || !strings.Contains(err.Error(), "selection file") {
		t.Errorf("a selection file that isn't there: %v", err)
	}
	if _, err := Build(Options{Out: out, Document: DocRun, Command: CommandDiscover, SelectionFile: filepath.Join(out, "selection.yaml")}); err == nil || !strings.Contains(err.Error(), DocOCSFInventory) {
		t.Errorf("a selection file for the run document: %v", err)
	}
}

func TestSelectionOwnersLookup(t *testing.T) {
	t.Parallel()
	o := selectionOwners{
		{"s", "t", "scoped"}:   report.OwnerCloud,
		{"", "t", "unscoped"}:  report.OwnerTerraformState,
		{"s", "t", "included"}: "",
		{"", "t", "included"}:  report.OwnerCloud,
	}
	for _, c := range []struct{ scope, id, want string }{
		{"s", "scoped", report.OwnerCloud},
		{"other", "scoped", ""},
		{"s", "unscoped", report.OwnerTerraformState},
		// An entry in the scope decides, even with no reason.
		{"s", "included", ""},
		{"s", "unlisted", ""},
	} {
		if got := o.ownerOf(c.scope, "t", c.id); got != c.want {
			t.Errorf("%s in %s: %q, want %q", c.id, c.scope, got, c.want)
		}
	}
}
