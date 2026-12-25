// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// estateListings counts the listings of the estate.
var estateListings atomic.Int32

// estateProvider is an AWS account with an instance of ours in each of two
// environments, the subnet it is in, which is ignored, and a VPC of another
// team's.
type estateProvider struct{ rootsProvider }

func (*estateProvider) Name() string { return "aws" }

func (*estateProvider) Scope(context.Context) (string, string, error) {
	return "111111111111", "eu-west-2", nil
}

func (*estateProvider) Lister(string) (harvest.Lister, error) { return estateService{}, nil }

func (*estateProvider) Tags(_ context.Context, resources []harvest.Resource) (map[string]map[string]string, error) {
	tags := map[string]map[string]string{}
	for _, r := range resources {
		env := "dev"
		if r.RawName == "pay-api" {
			env = "prod"
		}
		tags[tagKey(r)] = map[string]string{"Environment": env}
	}
	return tags, nil
}

type estateService struct{}

func (estateService) List(_ context.Context, s harvest.Settings) ([]harvest.Resource, error) {
	estateListings.Add(1)
	refs := map[string]string{"subnet_id": "subnet-ignored", "vpc_id": "vpc-sec"}
	return map[string][]harvest.Resource{
		"ec2": {
			harvest.Record("i-web", "pay-web", "aws_instance", "aws", refs),
			harvest.Record("i-api", "pay-api", "aws_instance", "aws", refs),
		},
		"subnet": {harvest.Record("subnet-ignored", "pay-net", "aws_subnet", "aws", map[string]string{"vpc_id": "vpc-sec"})},
		"vpc":    {harvest.RecordBare("vpc-sec", "sec-net", "aws_vpc", "aws")},
	}[s.Service], nil
}

// estateRun is one command over the estate, and every import ID an engine
// call of it was asked to write blocks for.
func estateRun(t *testing.T, options Options, imported *[]string) {
	t.Helper()
	f := &fakeEngine{}
	tools := f.tools()
	note := func(imports []rootfile.Import) {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, i := range imports {
			*imported = append(*imported, i.ID)
		}
	}
	generate, addTo := tools.generate, tools.addTo
	tools.generate = func(ctx context.Context, dir string, tf terraformRun, imports []rootfile.Import, o engine.Options, b *[]byte) (*engine.Result, error) {
		note(imports)
		return generate(ctx, dir, tf, imports, o, b)
	}
	tools.addTo = func(ctx context.Context, a, b tfrun.Terraform, c, root string, imports []rootfile.Import, o engine.Options, held map[engine.External]string) (*engine.Result, error) {
		note(imports)
		return addTo(ctx, a, b, c, root, imports, o, held)
	}
	run := NewRun()
	run.tools = tools
	run.ownership = shopTeams("ask")
	defer run.unlockOut()
	if err := run.loadIgnore(options.Ignore); err != nil {
		t.Fatal(err)
	}
	calls := []Call{{Provider: &estateProvider{}, Options: options}}
	if err := run.importScope(t.Context(), options, "", calls, engineSteps); err != nil {
		t.Fatal(err)
	}
	// Discover writes the selection file as the command ends.
	if options.discovers() {
		if err := run.finish(nil); err != nil {
			t.Fatal(err)
		}
	}
}

// Whatever way an import picks its resources, it writes no block for an
// ignored one or for another team's.
func TestNoImportPathTakesIgnoredOrAnotherTeams(t *testing.T) {
	services := []string{"ec2", "subnet", "vpc"}
	file := func(t *testing.T, f *selection.File) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "selection.yaml")
		f.Version = selection.Version
		if err := f.Save(path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	everything := func(t *testing.T) string {
		return file(t, &selection.File{Defaults: selection.Defaults{Include: true}})
	}
	onlyWeb := func(t *testing.T) string {
		return file(t, &selection.File{Resources: []selection.Resource{
			{Type: "aws_instance", ID: "i-web", Include: true},
			{Type: "aws_instance", ID: "i-api", Include: true},
		}})
	}
	for name, tc := range map[string]struct {
		// before runs the command an earlier run of the output would.
		before, set func(*testing.T, *Options)
	}{
		"--all":       {set: func(*testing.T, *Options) {}},
		"--selection": {set: func(t *testing.T, o *Options) { o.Mode, o.Selection = ModeSelection, everything(t) }},
		"--with-dependencies": {set: func(t *testing.T, o *Options) {
			o.Mode, o.Selection, o.WithDependencies = ModeSelection, onlyWeb(t), true
		}},
		"seeds":                {set: func(_ *testing.T, o *Options) { o.App = []string{"i-web", "i-api"} }},
		"seeds with what uses": {set: func(_ *testing.T, o *Options) { o.App, o.AppDependents = []string{"i-web", "i-api"}, true }},
		"--reuse-inventory": {
			before: func(t *testing.T, o *Options) {
				o.Mode, o.Selection = ModeDiscover, filepath.Join(t.TempDir(), "discovered.yaml")
			},
			set: func(_ *testing.T, o *Options) { o.Mode, o.ReuseInventory = ModeSelection, true },
		},
		"--incremental": {
			before: func(_ *testing.T, o *Options) { o.Services = []string{"ec2"} },
			set:    func(_ *testing.T, o *Options) { o.Services, o.Roots = services, RootsIncremental },
		},
		"merged environments": {set: func(_ *testing.T, o *Options) {
			o.EnvTags, o.MergeEnvironments, o.Layout = []string{"Environment"}, true, "{out}/{provider}/{env}/"
		}},
	} {
		t.Run(name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out")
			options := Options{Mode: ModeAll, Out: out, Layout: "{out}/{provider}/{service}/", Services: services, Modules: ModulesNone, ListParallel: 1}
			var imported []string
			if tc.before != nil {
				first := options
				tc.before(t, &first)
				estateRun(t, first, &imported)
				options.Selection = first.Selection
			}
			tc.set(t, &options)
			options.Ignore = ignoreList(t, "aws_subnet subnet-ignored")
			imported = nil
			listed := estateListings.Load()
			estateRun(t, options, &imported)
			if options.ReuseInventory && estateListings.Load() != listed {
				t.Error("listed again: the inventory wasn't reused")
			}
			slices.Sort(imported)
			for _, id := range []string{"subnet-ignored", "vpc-sec"} {
				if slices.Contains(imported, id) {
					t.Errorf("%s was imported: %v", id, imported)
				}
			}
			// Not vacuous: ours is imported. An incremental run has it from
			// the run before.
			if name != "--incremental" && !slices.Contains(imported, "i-web") {
				t.Errorf("imported %v, want i-web among them", imported)
			}
			if _, err := os.Stat(out); err != nil {
				t.Error(err)
			}
		})
	}
}
