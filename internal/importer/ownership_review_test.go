// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"path/filepath"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// shopTeams has payments, ours, with everything named pay-*, and security
// with everything named sec-*.
func shopTeams(unclear string) *selection.Ownership {
	return &selection.Ownership{Ours: []string{"payments"}, Unclear: unclear, Teams: []selection.Team{
		{Name: "payments", Match: []selection.Match{{Name: selection.Patterns{"pay-*"}}}},
		{Name: "security", Match: []selection.Match{{Name: selection.Patterns{"sec-*"}}}},
	}}
}

const shopScope = "aws/111111111111/eu-west-2"

// discoverShop runs what discover does with a listing, from the listing to
// the selection file at path, and returns the file's entries by type and ID.
func discoverShop(t *testing.T, path string, ownership *selection.Ownership, filtered bool, resources ...harvest.Resource) map[string]selection.Resource {
	t.Helper()
	r := NewRun()
	r.ownership = ownership
	return discoverRun(t, r, path, filtered, resources...)
}

// discoverRun is discoverShop with the run r.
func discoverRun(t *testing.T, r *Run, path string, filtered bool, resources ...harvest.Resource) map[string]selection.Resource {
	t.Helper()
	const shopScope = "aws/111111111111/eu-west-2"
	r.options = Options{Mode: ModeDiscover, Selection: path}
	listed := listing{resources: map[string][]harvest.Resource{"s": resources}}
	r.addDiscovered(listed, sourcesOf(t, listed, nil), shopScope, importIDForSelection)
	r.addOwned(listed, 0, importIDForSelection, nil)
	r.covered[coverKey(shopScope, "s")] = true
	r.filtered = filtered
	r.claimListed()
	r.ignoreListed()
	if err := r.writeSelection(false); err != nil {
		t.Fatal(err)
	}
	f, err := selection.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]selection.Resource{}
	for _, e := range f.Resources {
		entries[e.Type+" "+e.ID] = e
	}
	return entries
}

// editEntry changes an entry of the selection file at path, as a person does.
func editEntry(t *testing.T, path, key string, edit func(*selection.File, *selection.Resource)) {
	t.Helper()
	f, err := selection.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range f.Resources {
		if e := &f.Resources[i]; e.Type+" "+e.ID == key {
			edit(f, e)
		}
	}
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
}

// Settings imported by their resource's own ID, or that ID and more, as the
// listers record them, are parts of it.
func TestOwnershipSettingsImportedByTheirResourcesID(t *testing.T) {
	const account = "/subscriptions/0/resourceGroups/rg/providers/Microsoft.Storage/storageAccounts/logs"
	bare := func(id, typ string) harvest.Resource { return harvest.RecordBare(id, id, typ, "aws") }
	for _, unclear := range []string{"ask", "include"} {
		entries := discoverShop(t, filepath.Join(t.TempDir(), "s.yaml"), shopTeams(unclear), false,
			harvest.RecordBare("sec-data", "sec-data", "aws_s3_bucket", "aws"),
			bare("sec-data", "aws_s3_bucket_versioning"),
			bare("sec-data", "aws_s3_bucket_public_access_block"),
			bare("sec-data:all", "aws_s3_bucket_metric"),
			bare("sec-data,private", "aws_s3_bucket_acl"),
			harvest.RecordBare(account, "sec-logs", "azurerm_storage_account", "azurerm"),
			bare(account, "azurerm_storage_account_network_rules"),
			harvest.RecordBare("sec-site", "sec-site", "google_storage_bucket", "google"),
			bare("sec-site", "google_storage_bucket_acl"),
			harvest.RecordBare("pay-data", "pay-data", "aws_s3_bucket", "aws"),
			bare("pay-data", "aws_s3_bucket_versioning"),
		)
		for key, e := range entries {
			ours := e.ID == "pay-data"
			if e.Include != ours || (e.Team == "payments") != ours || (e.Team == "security") == ours {
				t.Errorf("unclear: %s: %s: include %v, team %q, reason %q", unclear, key, e.Include, e.Team, e.Reason)
			}
		}
	}
}

// unclear: include doesn't go past the file's defaults and rules.
func TestOwnershipUnclearIncludeFollowsTheFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.yaml")
	queue := harvest.RecordBare("q-1", "q-1", "aws_sqs_queue", "aws")
	discoverShop(t, path, shopTeams("include"), false, queue)
	editEntry(t, path, "aws_sqs_queue q-1", func(f *selection.File, e *selection.Resource) {
		f.Defaults.Include = false
		// An entry an earlier discover left out by the provider's default.
		e.Include, e.Reason = false, "default VPC"
	})
	got := discoverShop(t, path, shopTeams("include"), false, queue)["aws_sqs_queue q-1"]
	if got.Include || got.Reason != report.ReasonSelectionDefaults {
		t.Errorf("defaults.include false: %+v", got)
	}
}

// A part listed without what it is a part of isn't decided by itself.
func TestOwnershipPartWithoutItsResource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.yaml")
	function := harvest.Record("sec-fn", "sec-fn", "aws_lambda_function", "aws", map[string]string{"function_name": "sec-fn"})
	group := harvest.RecordBare("/aws/lambda/sec-fn", "lambda-logs", "aws_cloudwatch_log_group", "aws")
	const key = "aws_cloudwatch_log_group /aws/lambda/sec-fn"
	if got := discoverShop(t, path, shopTeams("include"), false, function, group)[key]; got.Include || got.Team != "security" {
		t.Fatalf("with its function: %+v", got)
	}
	// --services without lambda, and filters.
	for _, filtered := range []bool{false, true} {
		if got := discoverShop(t, path, shopTeams("include"), filtered, group)[key]; got.Include || got.Team != "security" {
			t.Errorf("filtered %v: the entry was decided again: %+v", filtered, got)
		}
	}
	// A new one says its owner is unclear, whatever unclear: include.
	got := discoverShop(t, filepath.Join(t.TempDir(), "s.yaml"), shopTeams("include"), false, group)[key]
	if got.Include || report.OwnerOf(got.Reason) != report.OwnerUnclear {
		t.Errorf("new: %+v", got)
	}
}

// What a person changes of a team's entry stays.
func TestOwnershipPersonsChangeWins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.yaml")
	role := harvest.RecordBare("sec-role", "sec-role", "aws_iam_role", "aws")
	const key = "aws_iam_role sec-role"
	discoverShop(t, path, shopTeams(""), false, role)
	editEntry(t, path, key, func(_ *selection.File, e *selection.Resource) { e.Include, e.Reason = true, "" })
	for range 2 {
		if got := discoverShop(t, path, shopTeams(""), false, role)[key]; !got.Include || got.Reason != "" || got.Team != "security" {
			t.Fatalf("included with the reason deleted: %+v", got)
		}
	}
	// One ownership included as ours is decided again when the team isn't.
	path = filepath.Join(t.TempDir(), "s.yaml")
	discoverShop(t, path, shopTeams(""), false, role)
	theirs := shopTeams("")
	theirs.Ours = []string{"security"}
	if got := discoverShop(t, path, theirs, false, role)[key]; !got.Include {
		t.Fatalf("ours now: %+v", got)
	}
	if got := discoverShop(t, path, shopTeams(""), false, role)[key]; got.Include || got.Reason != report.TeamPrefix+"security" {
		t.Errorf("not ours any more: %+v", got)
	}
}

// Without the section, what it left out is decided again.
func TestOwnershipSectionRemoved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "s.yaml")
	resources := []harvest.Resource{harvest.RecordBare("sec-role", "sec-role", "aws_iam_role", "aws"), harvest.RecordBare("q-1", "q-1", "aws_sqs_queue", "aws")}
	discoverShop(t, path, shopTeams(""), false, resources...)
	for key, got := range discoverShop(t, path, nil, false, resources...) {
		if !got.Include || got.Reason != "" || got.Team != "" || !got.New {
			t.Errorf("%s: %+v", key, got)
		}
	}
}

// A person who leaves out an unclear resource that was included decides it.
func TestOwnershipPersonExcludesUnclearIncluded(t *testing.T) {
	why := report.Decided(report.UnclearPrefix + "no team claims it" + report.UnclearIncluded)
	var r report.Report
	r.Exclude(shopScope, "aws_sqs_queue", "q-1", why)
	if got := r.Excluded[0].ManagedBy(); got != report.OwnerSelection {
		t.Errorf("owner %q, want %q", got, report.OwnerSelection)
	}
}

// A part whose resource --services leaves out says its owner is unclear,
// whichever way its parent is told.
func TestOwnershipPartOfAServiceLeftOut(t *testing.T) {
	for typ, id := range map[string]string{
		"aws_lb_listener_rule":  "arn:aws:elasticloadbalancing:eu-west-2:111111111111:listener-rule/app/x/1/2/3",
		"azurerm_subnet":        "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Network/virtualNetworks/v/subnets/n",
		"google_dns_record_set": "projects/p/managedZones/z/rrsets/a./A",
		"google_sql_database":   "projects/p/instances/i/databases/d",
	} {
		part := harvest.RecordBare(id, "part", typ, "aws")
		got := discoverShop(t, filepath.Join(t.TempDir(), "s.yaml"), shopTeams("include"), false, part)[typ+" "+id]
		if got.Include || got.Reason != report.UnclearPrefix+"the resource it is part of wasn't listed" {
			t.Errorf("%s: %+v", typ, got)
		}
	}
}
