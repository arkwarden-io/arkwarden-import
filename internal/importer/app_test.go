// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// discoverApp runs discover's listing step over listed with options and
// the provider's defaults, and returns what the run lists by ID: whether it
// includes the resource, and why it doesn't.
func discoverApp(t *testing.T, listed listing, defaults map[string]string, options Options) (*Run, map[string]selection.Resource) {
	t.Helper()
	options.Mode = ModeDiscover
	run := NewRun()
	run.options = options
	run.addDiscoveredIn(listed, sourcesOf(t, listed, defaults), "aws/1/eu-west-2", importIDForSelection, appScopeOf(options, nil))
	byID := map[string]selection.Resource{}
	for _, l := range run.listed {
		byID[l.ID] = l
	}
	return run, byID
}

func includedIDs(byID map[string]selection.Resource) []string {
	var ids []string
	for id, r := range byID {
		if r.Include {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

// taggedListing is listedWithDependencies with the tags the listing read: the
// instance and the default VPC's subnet carry app=shop.
func taggedListing() listing {
	listed := listing{resources: listedWithDependencies(), tags: map[string]map[string]string{}}
	listed.tags["aws_instance i-1"] = map[string]string{"app": "shop"}
	listed.tags["aws_subnet subnet-default"] = map[string]string{"app": "shop", "team": "x"}
	return listed
}

func TestDiscoverApp(t *testing.T) {
	defaults := map[string]string{"aws_vpc vpc-default": "default VPC"}
	// Every ID listedWithDependencies lists.
	all := []string{"i-1", "subnet-default", "subnet-gone", "subnet-shop", "vpc-default", "vpc-idle", "vpc-shop"}
	for _, tc := range []struct {
		name       string
		app        []string
		dependents bool
		want       []string
		// reasons are the reasons of the resources not included that aren't
		// outside the application.
		reasons map[string]string
	}{
		{
			name: "an instance brings its subnet and VPC",
			app:  []string{"i-1"},
			want: []string{"i-1", "subnet-shop", "vpc-shop"},
			reasons: map[string]string{
				"vpc-default": "default VPC",
			},
		},
		{
			name: "a seed the defaults exclude stays excluded, with their reason",
			app:  []string{"vpc-default"},
			want: nil,
			reasons: map[string]string{
				"vpc-default": "default VPC",
			},
		},
		{
			name:       "its dependents come in, the seed not",
			app:        []string{"vpc-default"},
			dependents: true,
			want:       []string{"subnet-default"},
			reasons:    map[string]string{"vpc-default": "default VPC"},
		},
		{
			name: "a tag seed names several resources, and the default VPC they need stays out",
			app:  []string{"tag:app=shop"},
			want: []string{"i-1", "subnet-default", "subnet-shop", "vpc-shop"},
			reasons: map[string]string{
				"vpc-default": "default VPC",
			},
		},
		{
			name: "seeds of both kinds add up",
			app:  []string{"vpc-idle", "tag:team=x"},
			want: []string{"subnet-default", "vpc-idle"},
			reasons: map[string]string{
				"vpc-default": "default VPC",
			},
		},
		{
			name:       "dependents of a VPC are everything in it, and what is in that",
			app:        []string{"vpc-shop"},
			dependents: true,
			want:       []string{"i-1", "subnet-shop", "vpc-shop"},
			reasons:    map[string]string{"vpc-default": "default VPC"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, byID := discoverApp(t, taggedListing(), defaults, Options{App: tc.app, AppDependents: tc.dependents})
			if got := includedIDs(byID); !slices.Equal(got, tc.want) {
				t.Errorf("included %v, want %v", got, tc.want)
			}
			if len(byID) != len(all) {
				t.Errorf("listed %d resources, want %d", len(byID), len(all))
			}
			for id, r := range byID {
				if r.Include {
					if r.Reason != "" {
						t.Errorf("%s is included with the reason %q", id, r.Reason)
					}
					continue
				}
				if want, ok := tc.reasons[id]; ok {
					if r.Reason != want {
						t.Errorf("%s: reason %q, want the defaults' %q", id, r.Reason, want)
					}
					continue
				}
				if !strings.HasPrefix(r.Reason, report.OutsideAppPrefix) || !strings.Contains(r.Reason, tc.app[0]) || !strings.Contains(r.Reason, "(--app") {
					t.Errorf("%s: reason %q, want one that names the application", id, r.Reason)
				}
			}
		})
	}
}

// Without --app, the selection is what the defaults make of it.
func TestDiscoverWithoutApp(t *testing.T) {
	_, byID := discoverApp(t, taggedListing(), map[string]string{"aws_vpc vpc-default": "default VPC"}, Options{})
	if len(includedIDs(byID)) != 6 || byID["vpc-default"].Reason != "default VPC" {
		t.Errorf("selection: %+v", byID)
	}
}

// The reason says what the application is, shortened for many seeds.
func TestAppReason(t *testing.T) {
	for _, tc := range []struct {
		app        []string
		dependents bool
		want       string
	}{
		{[]string{"vpc-1"}, false, "outside the application scope: not vpc-1 or what they need (--app)"},
		{[]string{"tag:app=a", "vpc-1"}, true, "outside the application scope: not tag:app=a, vpc-1, what they need or what refers to them (--app, --app-dependents)"},
		{[]string{"a", "b", "c", "d", "e"}, false, "outside the application scope: not a, b, c and 2 more or what they need (--app)"},
	} {
		if got := appScopeOf(Options{App: tc.app, AppDependents: tc.dependents}, nil).reason(); got != tc.want {
			t.Errorf("%v: reason %q, want %q", tc.app, got, tc.want)
		}
	}
	if appScopeOf(Options{AppDependents: true}, nil) != nil {
		t.Error("no seeds, but an application")
	}
}

// A seed that names no listed resource fails the run, naming it, where one
// that does doesn't, wherever the call that listed it ran.
func TestUnknownSeeds(t *testing.T) {
	options := Options{App: []string{"i-1", "tag:app=none", "i-404"}}
	run, _ := discoverApp(t, taggedListing(), nil, options)
	err := run.unknownSeeds()
	if err == nil || !strings.Contains(err.Error(), "tag:app=none, i-404") || strings.Contains(err.Error(), "i-1,") || strings.Contains(err.Error(), "failed") {
		t.Errorf("err = %v, want one that names the two seeds", err)
	}
	if got := report.ExitCode(err); got != report.ExitCouldNotRun {
		t.Errorf("exit code %d, want %d", got, report.ExitCouldNotRun)
	}

	// What another call listed counts, as its child run merges in.
	other := NewRun()
	other.options = run.options
	other.appFound["tag:app=none"], other.appFound["i-404"] = true, true
	run.discoverState.add(&other.discoverState)
	if err := run.unknownSeeds(); err != nil {
		t.Errorf("seeds found by another call: %v", err)
	}

	// A failure to list may be why.
	run.appFound = map[string]bool{}
	run.failures = append(run.failures, errors.New("boom"))
	if err := run.unknownSeeds(); err == nil || !strings.Contains(err.Error(), "failed to list") {
		t.Errorf("with failures: %v", err)
	}
	if err := NewRun().unknownSeeds(); err != nil {
		t.Errorf("without --app: %v", err)
	}
}

// finish writes no selection file for a seed that matches nothing.
func TestFinishWithUnknownSeedWritesNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "selection.yaml")
	run, _ := discoverApp(t, taggedListing(), nil, Options{App: []string{"i-404"}, Selection: path, Out: t.TempDir()})
	run.used = true
	err := run.finish(nil)
	if err == nil || !strings.Contains(err.Error(), "i-404") || report.ExitCode(err) != report.ExitCouldNotRun {
		t.Fatalf("finish: %v", err)
	}
	if _, loadErr := selection.Load(path); loadErr == nil {
		t.Error("a selection file was written")
	}
}

func TestCheckApp(t *testing.T) {
	for _, tc := range []struct {
		name    string
		options Options
		want    string
	}{
		{"discover with seeds", Options{Mode: ModeDiscover, App: []string{"vpc-1", "tag:a=b"}}, ""},
		{"discover with dependents", Options{Mode: ModeDiscover, App: []string{"vpc-1"}, AppDependents: true}, ""},
		{"discover without any", Options{Mode: ModeDiscover}, ""},
		{"dependents alone", Options{Mode: ModeDiscover, AppDependents: true}, "--app-dependents needs --app"},
		{"a seed that doesn't parse", Options{Mode: ModeDiscover, App: []string{"tag:"}}, "--app: "},
		{"an empty seed", Options{Mode: ModeDiscover, App: []string{""}}, "--app: "},
		{"an import with seeds", Options{Mode: ModeAll, App: []string{"vpc-1"}}, "are for discover"},
		{"an import with dependents", Options{Selection: "s.yaml", AppDependents: true}, "are for discover"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := checkModes(tc.options)
			switch {
			case tc.want == "" && err != nil:
				t.Errorf("err = %v", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("err = %v, want it to say %q", err, tc.want)
			}
		})
	}
}

// Running discover again with another application, or none, works the
// decisions it made out again, and keeps people's.
func TestDiscoverAppAgain(t *testing.T) {
	path := filepath.Join(t.TempDir(), "selection.yaml")
	write := func(options Options) map[string]selection.Resource {
		t.Helper()
		options.Selection = path
		run, _ := discoverApp(t, taggedListing(), nil, options)
		run.options = options
		run.options.Mode = ModeDiscover
		if err := run.writeSelection(false); err != nil {
			t.Fatal(err)
		}
		f, err := selection.Load(path)
		if err != nil {
			t.Fatal(err)
		}
		byID := map[string]selection.Resource{}
		for _, r := range f.Resources {
			byID[r.ID] = r
		}
		return byID
	}
	scope := func(byID map[string]selection.Resource) []string {
		var ids []string
		for id, r := range byID {
			if r.Include {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		return ids
	}

	first := write(Options{App: []string{"i-1"}})
	if want := []string{"i-1", "subnet-shop", "vpc-shop"}; !reflect.DeepEqual(scope(first), want) {
		t.Fatalf("first: %v, want %v", scope(first), want)
	}
	if first["vpc-idle"].Reason == "" || first["vpc-idle"].New {
		t.Errorf("an entry left out of the application: %+v", first["vpc-idle"])
	}

	// Another application: what it needs comes in, marked for review, and
	// what the first took in but this doesn't need goes out.
	second := write(Options{App: []string{"vpc-idle"}})
	if want := []string{"vpc-idle"}; !reflect.DeepEqual(scope(second), want) {
		t.Errorf("second: %v, want %v", scope(second), want)
	}
	if !second["vpc-idle"].New || !second["i-1"].New {
		t.Errorf("the changes aren't marked new: %+v %+v", second["vpc-idle"], second["i-1"])
	}

	// People's decision on an entry the application leaves out stays.
	f, err := selection.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	for i := range f.Resources {
		if f.Resources[i].ID == "vpc-shop" {
			f.Resources[i].Include, f.Resources[i].Note = true, "keep"
		}
	}
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	third := write(Options{App: []string{"vpc-idle"}})
	if !third["vpc-shop"].Include {
		t.Errorf("an entry with a note: %+v", third["vpc-shop"])
	}

	// No application: everything the defaults include is back.
	last := write(Options{})
	if got := len(scope(last)); got != 7 {
		t.Errorf("without --app: %v included, want all 7", scope(last))
	}
}
