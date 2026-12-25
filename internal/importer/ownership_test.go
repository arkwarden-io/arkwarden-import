// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// security owns the shop's VPC, and payments everything named web.
func testTeams() *selection.Ownership {
	return &selection.Ownership{Ours: []string{"payments"}, Teams: []selection.Team{
		{Name: "payments", Match: []selection.Match{{Name: selection.Patterns{"web", "shop-a"}}}},
		{Name: "security", Match: []selection.Match{{ID: selection.Patterns{"vpc-shop"}}}},
	}}
}

// Another team's resource is never imported, nor added as a dependency, by
// --all or by a selection file's rules and defaults; what nobody claims is
// left out too.
func TestOwnershipDecidesWhatAnImportTakes(t *testing.T) {
	listed := listing{resources: listedWithDependencies()}
	for name, f := range map[string]*selection.File{"--all": nil, "--selection": {Version: selection.Version, Defaults: selection.Defaults{Include: true}}} {
		run := NewRun()
		run.ownership = testTeams()
		selected, _ := run.selectResources(listed, sourcesOf(t, listed, nil), f, "aws/1/eu-west-2", "", importIDForSelection)
		if want := []string{"i-1", "subnet-shop"}; !reflect.DeepEqual(selectedIDs(selected), want) {
			t.Errorf("%s: selected %v, want %v", name, selectedIDs(selected), want)
		}
		for _, e := range run.report.Excluded {
			if e.ID == "vpc-shop" && (e.Owner != report.OwnerTeam || e.Reason != report.TeamPrefix+"security") {
				t.Errorf("%s: %+v", name, e)
			}
			if e.ID == "vpc-idle" && e.Owner != report.OwnerUnclear {
				t.Errorf("%s: %+v", name, e)
			}
		}
	}

	run := NewRun()
	run.ownership = testTeams()
	f := &selection.File{Version: selection.Version, Resources: []selection.Resource{{Type: "aws_subnet", ID: "subnet-shop", Include: true}}}
	selected, _ := run.selectWithDependencies(listed, sourcesOf(t, listed, nil), f, "aws/1/eu-west-2", "", importIDForSelection, &dependencyCase{})
	if want := []string{"subnet-shop"}; !reflect.DeepEqual(selectedIDs(selected), want) {
		t.Errorf("--with-dependencies: selected %v, want %v", selectedIDs(selected), want)
	}

	// A person's entry wins.
	run = NewRun()
	run.ownership = testTeams()
	f = &selection.File{Version: selection.Version, Resources: []selection.Resource{{Type: "aws_vpc", ID: "vpc-shop", Include: true, Reason: report.TeamPrefix + "security", Team: "security"}}}
	selected, _ = run.selectResources(listed, sourcesOf(t, listed, nil), f, "aws/1/eu-west-2", "", importIDForSelection)
	if !slices.Contains(selectedIDs(selected), "vpc-shop") || len(run.report.Warnings) != 0 {
		t.Errorf("selected %v, warnings %v", selectedIDs(selected), run.report.Warnings)
	}
}

// discover writes each entry's team and why the others are left out, and
// counts them by team.
func TestOwnershipInDiscover(t *testing.T) {
	dir := t.TempDir()
	options := Options{Mode: ModeDiscover, Out: filepath.Join(dir, "out"), Selection: filepath.Join(dir, "selection.yaml"), Services: []string{"good"}, ListParallel: 1}
	discover := func() (*Run, *selection.File) {
		run := NewRun()
		run.ownership = &selection.Ownership{Ours: []string{"payments"}, Teams: []selection.Team{
			{Name: "payments"},
			{Name: "security", Match: []selection.Match{{ID: selection.Patterns{"id-1"}}}},
		}}
		cmd := Command{
			Options:  options,
			Provider: &knownProvider{services: options.Services},
			Plan: func(context.Context, Options) (Plan, error) {
				return oneScope([]Call{{Provider: &fakeProvider{}, Options: options, Settings: testSettings{"eu-west-2"}}}), nil
			},
		}
		if err := run.finish(run.Import(t.Context(), cmd)); err != nil {
			t.Fatal(err)
		}
		f, err := selection.Load(options.Selection)
		if err != nil {
			t.Fatal(err)
		}
		return run, f
	}
	run, f := discover()
	if len(f.Resources) != 1 || f.Resources[0].Include || f.Resources[0].Team != "security" || f.Resources[0].Reason != report.TeamPrefix+"security" {
		t.Fatalf("resources: %+v", f.Resources)
	}
	d := run.summary()
	if d.OtherTeam != 1 || len(d.Teams) != 1 || d.Teams[0].Team != "security" || d.Teams[0].Listed != 1 {
		t.Errorf("summary: %+v %+v", d.DiscoveryCount, d.Teams)
	}
	// Again, the same.
	if _, f = discover(); len(f.Resources) != 1 || f.Resources[0].Include || f.Resources[0].New {
		t.Errorf("again: %+v", f.Resources)
	}
	// --reuse-inventory decides from the saved records.
	inv := listingOf([]record{{Service: "good", Type: "aws_s3_bucket", ID: "b", ImportID: "b", Name: "b"}}, []string{"good"})
	r := NewRun()
	r.ownership = testTeams()
	selected, _ := r.selectResources(inv, sourcesOf(t, inv, nil), nil, "aws/1/eu-west-2", "", func(res harvest.Resource) (string, bool) { return res.Observed.ID, true })
	if len(selectedIDs(selected)) != 0 {
		t.Errorf("selected %v", selectedIDs(selected))
	}
}
