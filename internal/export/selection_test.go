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

// labelsByName returns the labels of each event's resource that say what
// manages it, by the resource's name (the IDs are in the golden); the
// severity labels are left out, as the golden and TestOCSFInventoryLabelsTheTier
// have them.
func labelsByName(t *testing.T, content []byte) map[string][]string {
	t.Helper()
	var doc ocsfDoc
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, e := range doc.Events {
		for _, l := range e.Resources[0].Labels {
			if !strings.HasPrefix(l, "severity") {
				got[e.Resources[0].Name] = append(got[e.Resources[0].Name], l)
			}
		}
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
	// An import has the reasons in its report: a selection file would say nothing it doesn't.
	if _, err := Build(Options{Out: out, Document: DocOCSFInventory, Command: CommandImport, SelectionFile: filepath.Join(out, "selection.yaml")}); err == nil || !strings.Contains(err.Error(), CommandDiscover) {
		t.Errorf("a selection file for the OCSF inventory of an import: %v", err)
	}
}

func TestSelectionOwnersLookup(t *testing.T) {
	t.Parallel()
	o := selectionOwners{
		{"s", "t", "scoped"}:   {owner: report.OwnerCloud},
		{"", "t", "unscoped"}:  {owner: report.OwnerTerraformState},
		{"s", "t", "included"}: {owner: ""},
		{"", "t", "included"}:  {owner: report.OwnerCloud},
	}
	for _, c := range []struct {
		scope, id string
		listedIn  int
		want      string
	}{
		{"s", "scoped", 1, report.OwnerCloud},
		{"other", "scoped", 1, ""},
		{"s", "unscoped", 1, report.OwnerTerraformState},
		// An entry with no scope can't say which of two accounts' resources it
		// is for.
		{"s", "unscoped", 2, ""},
		// An entry in the scope decides, even with no reason.
		{"s", "included", 1, ""},
		{"s", "unlisted", 1, ""},
	} {
		if got := o.ownerOf(c.scope, "t", c.id, c.listedIn); got.owner != c.want {
			t.Errorf("%s in %s listed in %d: %q, want %q", c.id, c.scope, c.listedIn, got.owner, c.want)
		}
	}
}

// A scope-less entry of a file written before discover recorded scopes is
// for the resource if the inventories list one of its type and ID, and for
// none when two accounts list the same ID.
func TestStampLeavesAScopelessEntryOffAmbiguousIDs(t *testing.T) {
	t.Parallel()
	o := selectionOwners{{"", "aws_iam_role", "deploy"}: {owner: report.OwnerTerraformState}, {"", "aws_iam_role", "solo"}: {owner: report.OwnerTerraformState}}
	listed := []listedResource{
		{Scope: "aws/111111111111/global", Type: "aws_iam_role", ID: "deploy"},
		{Scope: "aws/222222222222/global", Type: "aws_iam_role", ID: "deploy"},
		{Scope: "aws/111111111111/global", Type: "aws_iam_role", ID: "solo"},
	}
	o.stamp(listed, nil)
	if listed[0].Owner != "" || listed[1].Owner != "" {
		t.Errorf("the role listed in two accounts took the scope-less entry: %q, %q", listed[0].Owner, listed[1].Owner)
	}
	if listed[2].Owner != report.OwnerTerraformState {
		t.Errorf("the role listed once: %q, want the entry's owner", listed[2].Owner)
	}
}

// scopeOfAWS stands in for the AWS provider's ScopeOfService: IAM is kept in
// the global scope whatever region listed it.
func scopeOfAWS(provider, service, scope string) string {
	if provider == "aws" && service == "iam" {
		return strings.TrimSuffix(scope, "eu-west-2") + "global"
	}
	return scope
}

// A discover without --regions lists a global service in the profile's
// region, and the selection file keeps its resources in the global scope:
// the join goes by the scope the provider keeps the service in, so the IAM
// role is managed and the regional VPC still is, and neither is taken for the
// other's.
func TestOCSFInventoryOfDiscoverJoinsGlobalServicesByTheirScope(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	inv := map[string]any{"version": 2, "provider": "aws", "scope": scope, "services": []string{"iam", "vpc"}, "records": []map[string]any{
		{"service": "iam", "provider": "aws", "type": "aws_iam_role", "id": "deploy", "name": "role"},
		{"service": "vpc", "provider": "aws", "type": "aws_vpc", "id": "vpc-1", "name": "vpc"},
		{"service": "vpc", "provider": "aws", "type": "aws_vpc", "id": "vpc-2", "name": "elsewhere"},
	}}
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
	// vpc-2's entry is in another region than the inventory's, so it joins nothing.
	const selection = `version: 1
defaults:
  include: true
resources:
  - type: aws_iam_role
    id: deploy
    service: iam
    scope: aws/123456789012/global
    include: false
    reason: already managed by Terraform (prod.tfstate)
  - type: aws_vpc
    id: vpc-1
    service: vpc
    scope: aws/123456789012/eu-west-2
    include: false
    reason: already managed by Terraform (prod.tfstate)
  - type: aws_vpc
    id: vpc-2
    service: vpc
    scope: aws/123456789012/global
    include: false
    reason: already managed by Terraform (prod.tfstate)
`
	file := filepath.Join(out, "selection.yaml")
	if err := os.WriteFile(file, []byte(selection), 0o600); err != nil {
		t.Fatal(err)
	}
	managed := []string{"status:managed", "status_basis:state", "owner:terraform_state"}
	unmanaged := []string{"status:unmanaged", "status_basis:none"}
	for name, c := range map[string]struct {
		scopeOf func(provider, service, scope string) string
		want    map[string][]string
	}{
		// Without the hook the role, listed in eu-west-2, misses its entry in global.
		"no hook":   {nil, map[string][]string{"role": unmanaged, "vpc": managed, "elsewhere": unmanaged}},
		"with hook": {scopeOfAWS, map[string][]string{"role": managed, "vpc": managed, "elsewhere": unmanaged}},
	} {
		got := labelsByName(t, build(t, Options{Out: out, Document: DocOCSFInventory, Command: CommandDiscover, SelectionFile: file, ScopeOfService: c.scopeOf}))
		for resource, want := range c.want {
			if !slices.Equal(got[resource], want) {
				t.Errorf("%s: %s: labels %v, want %v", name, resource, got[resource], want)
			}
		}
	}
}

// A resource listed once in a scope the provider keeps a service in isn't
// listed "in more than one" because two calls listed it, so a scope-less
// entry still names it.
func TestStampCountsScopesTheProviderKeepsNotCalls(t *testing.T) {
	t.Parallel()
	o := selectionOwners{{"", "aws_iam_role", "deploy"}: {owner: report.OwnerTerraformState}}
	listed := []listedResource{
		{Scope: "aws/111111111111/eu-west-2", Provider: "aws", Service: "iam", Type: "aws_iam_role", ID: "deploy"},
		{Scope: "aws/111111111111/global", Provider: "aws", Service: "iam", Type: "aws_iam_role", ID: "deploy"},
	}
	scopeOf := func(_, _, _ string) string { return "aws/111111111111/global" }
	o.stamp(listed, scopeOf)
	if listed[0].Owner != report.OwnerTerraformState || listed[1].Owner != report.OwnerTerraformState {
		t.Errorf("the role listed by two calls: %q, %q, want the entry's owner", listed[0].Owner, listed[1].Owner)
	}
}
