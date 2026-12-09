// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package estate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

const (
	regional = "aws/123456789012/eu-west-2"
	global   = "aws/123456789012/global"
)

var allServices = []string{"iam", "kms", "logs", "s3", "sqs", "vpc"}

func inv(services []string, mutate func(*InventoryListing)) InventoryListing {
	l := InventoryListing{Provider: "aws", Scope: regional, Services: services}
	if mutate != nil {
		mutate(&l)
	}
	return l
}

func TestListing(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		listings []InventoryListing
		provider func(string) *ProviderInfo
		scope    string
		status   string
		// unlisted is the number of types not listed in full, -1 for none said.
		unlisted int
	}{
		"no inventory":     {nil, fakeAWS, regional, ListingUnknown, -1},
		"every service":    {[]InventoryListing{inv(allServices, nil)}, fakeAWS, regional, ListingComplete, 1},
		"the global scope": {[]InventoryListing{inv(allServices, nil)}, fakeAWS, global, ListingComplete, 1},
		"a service left out": {
			[]InventoryListing{inv([]string{"iam", "kms", "logs", "s3", "vpc"}, nil)}, fakeAWS, regional, ListingPartial, 2,
		},
		"only s3, so the global scope has none of its services": {
			[]InventoryListing{inv([]string{"s3"}, nil)}, fakeAWS, global, ListingPartial, 3,
		},
		"a filter": {
			[]InventoryListing{inv(allServices, func(l *InventoryListing) { l.Filtered = true })}, fakeAWS, regional, ListingPartial, 7,
		},
		"a service that failed": {
			[]InventoryListing{inv(allServices, func(l *InventoryListing) { l.Failures = []string{"service s3: AccessDenied"} })}, fakeAWS, regional, ListingPartial, 2,
		},
		"a failure that names no service": {
			[]InventoryListing{inv(allServices, func(l *InventoryListing) { l.Failures = []string{"boom"} })}, fakeAWS, regional, ListingPartial, 7,
		},
		"narrowed by --resource-group": {
			[]InventoryListing{inv(allServices, func(l *InventoryListing) { l.Narrowed = []string{"--resource-group=rg1"} })}, fakeAWS, regional, ListingPartial, 7,
		},
		"narrowed by --resource-explorer, and no provider to say more": {
			[]InventoryListing{inv(allServices, func(l *InventoryListing) { l.Narrowed = []string{"--resource-explorer"} })}, nil, regional, ListingPartial, -1,
		},
		"narrowed in one inventory, whole in another": {
			[]InventoryListing{
				inv(allServices, func(l *InventoryListing) { l.Narrowed = []string{"--resource-explorer"} }),
				inv(allServices, nil),
			}, fakeAWS, regional, ListingComplete, 1,
		},
		"a failure to read tags": {
			[]InventoryListing{inv(allServices, func(l *InventoryListing) { l.Failures = []string{"tags: couldn't read them: denied"} })}, fakeAWS, regional, ListingComplete, 1,
		},
		"no provider to read it with": {[]InventoryListing{inv(allServices, nil)}, nil, regional, ListingUnknown, -1},
		"a provider this build lacks": {
			[]InventoryListing{inv(allServices, func(l *InventoryListing) { l.Provider = "azurerm" })}, fakeAWS, regional, ListingUnknown, -1,
		},
		"a filter, and no provider to say more": {
			[]InventoryListing{inv(allServices, func(l *InventoryListing) { l.Filtered = true })}, nil, regional, ListingPartial, -1,
		},
		"a second inventory that listed in full": {
			[]InventoryListing{
				inv([]string{"s3"}, nil),
				inv(allServices, nil),
			}, fakeAWS, regional, ListingComplete, 1,
		},
		"a scope no inventory lists": {[]InventoryListing{inv(allServices, nil)}, fakeAWS, "aws/999999999999/eu-west-2", ListingUnknown, -1},
	} {
		got := listingsOf(tc.listings, tc.provider).of(tc.scope)
		if got.Status != tc.status {
			t.Errorf("%s: status %s, want %s", name, got.Status, tc.status)
		}
		switch {
		case tc.unlisted < 0 && got.UnlistedTypes != nil:
			t.Errorf("%s: unlisted types %d, want none said", name, *got.UnlistedTypes)
		case tc.unlisted >= 0 && got.UnlistedTypes == nil:
			t.Errorf("%s: no unlisted types said, want %d", name, tc.unlisted)
		case tc.unlisted >= 0 && *got.UnlistedTypes != tc.unlisted:
			t.Errorf("%s: unlisted types %d, want %d", name, *got.UnlistedTypes, tc.unlisted)
		}
	}
}

func TestListingInTheReport(t *testing.T) {
	t.Parallel()
	r := fixtureReport(t, Options{})
	got := map[string]string{}
	for _, s := range r.Scopes {
		got[s.Scope] = s.Listing.Status
	}
	want := map[string]string{regional: ListingPartial, global: ListingComplete, "google/acme-prod/europe-west2": ListingUnknown}
	for scope, status := range want {
		if got[scope] != status {
			t.Errorf("%s: listing %s, want %s", scope, got[scope], status)
		}
	}
}

func TestLoad(t *testing.T) {
	t.Parallel()
	path, out := fixture(t)
	in, err := Load(path, out)
	if err != nil || len(in.Entries) != 18 || len(in.Listings) != 1 {
		t.Fatalf("Load = %d entries, %d listings, %v", len(in.Entries), len(in.Listings), err)
	}
	if l := in.Listings[0]; l.Provider != "aws" || l.Scope != regional || l.Filtered || len(l.Services) != 5 {
		t.Errorf("listing = %+v", l)
	}
	// Without a directory, or one with no inventory, the selection file alone.
	for _, dir := range []string{"", t.TempDir()} {
		in, err := Load(path, dir)
		if err != nil || len(in.Entries) != 18 || len(in.Listings) != 0 {
			t.Errorf("Load(%q) = %d entries, %d listings, %v", dir, len(in.Entries), len(in.Listings), err)
		}
	}
}

func TestLoadErrors(t *testing.T) {
	t.Parallel()
	if _, err := Load(filepath.Join(t.TempDir(), "selection.yaml"), ""); err == nil || !strings.Contains(err.Error(), "selection file") {
		t.Errorf("a missing selection file: %v", err)
	}
	bad := filepath.Join(t.TempDir(), "selection.yaml")
	if err := os.WriteFile(bad, []byte("version: 7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(bad, ""); err == nil {
		t.Error("a selection file of another version")
	}

	out := t.TempDir()
	writeInventory(t, out, "aws-0.json", map[string]any{"provider": "aws", "scope": regional})
	dir := filepath.Join(out, inventoryDir)
	old, err := os.ReadFile(filepath.Join(dir, "aws-0.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "aws-0.json"), []byte(strings.Replace(string(old), `"version":2`, `"version":1`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load("testdata/selection.yaml", out); err == nil || !strings.Contains(err.Error(), "run discover again") {
		t.Errorf("an inventory of another version: %v", err)
	}

	// The list of the last run names the inventories to read, by name alone.
	for name, list := range map[string]string{"a path": "../aws-0.json\n", "a file that isn't there": "aws-1.json\n", "not an inventory": "aws-0.txt\n"} {
		if err := os.WriteFile(filepath.Join(dir, inventoryListFile), []byte(list), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := Load("testdata/selection.yaml", out); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// TestLoadReadsTheLastRunsInventories: an inventory an earlier discover left
// in the directory, which the list doesn't name, is not read.
func TestLoadReadsTheLastRunsInventories(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	writeInventory(t, out, "aws-0.json", map[string]any{"provider": "aws", "scope": regional})
	writeInventory(t, out, "aws-1.json", map[string]any{"provider": "aws", "scope": global})
	if err := os.WriteFile(filepath.Join(out, inventoryDir, inventoryListFile), []byte("aws-1.json\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	in, err := Load("testdata/selection.yaml", out)
	if err != nil || len(in.Listings) != 1 || in.Listings[0].Scope != global {
		t.Errorf("Load = %+v, %v", in.Listings, err)
	}
}

// An entry that has no reason and is included is what nothing manages; one
// that is excluded by hand is people's decision.
func TestOwnerOf(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		e    selection.Resource
		want string
	}{
		"included, no reason": {selection.Resource{Include: true}, ""},
		"excluded by hand":    {selection.Resource{Reason: "excluded in the selection file"}, "selection"},
		"excluded, no reason": {selection.Resource{}, "selection"},
		"in a state":          {selection.Resource{Reason: "already managed by Terraform (a.tfstate)"}, "terraform_state"},
		"included, in state":  {selection.Resource{Include: true, Reason: "already managed by Terraform (a.tfstate)"}, "terraform_state"},
		"by its tags":         {selection.Resource{Reason: "already managed by Terraform (per its tag a=b)"}, "terraform_tag"},
		"another tool":        {selection.Resource{Reason: "managed by Pulumi (per its tag ManagedBy=pulumi)"}, "other_tool"},
		"the cloud":           {selection.Resource{Reason: "default VPC"}, "cloud"},
	} {
		if got := ownerOf(tc.e); got != tc.want {
			t.Errorf("%s: ownerOf = %q, want %q", name, got, tc.want)
		}
	}
}

// A saved inventory's "narrowed" is read, and one without it, as an earlier
// release wrote, reads as not narrowed.
func TestLoadReadsTheNarrowing(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	writeInventory(t, out, "aws-0.json", map[string]any{"provider": "aws", "scope": regional, "services": allServices, "narrowed": []string{"--resource-explorer"}})
	writeInventory(t, out, "aws-1.json", map[string]any{"provider": "aws", "scope": global, "services": allServices})
	in, err := Load("testdata/selection.yaml", out)
	if err != nil || len(in.Listings) != 2 {
		t.Fatalf("Load = %+v, %v", in.Listings, err)
	}
	if got := in.Listings[0].Narrowed; len(got) != 1 || got[0] != "--resource-explorer" {
		t.Errorf("narrowed = %v", got)
	}
	if in.Listings[1].Narrowed != nil {
		t.Errorf("an inventory without it is narrowed: %v", in.Listings[1].Narrowed)
	}
	r := Build(in, Options{Provider: fakeAWS})
	got := map[string]string{}
	for _, s := range r.Scopes {
		got[s.Scope] = s.Listing.Status
	}
	if got[regional] != ListingPartial || got[global] != ListingComplete {
		t.Errorf("listings = %v, want %s partial and %s complete", got, regional, global)
	}
}
