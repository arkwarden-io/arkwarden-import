// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package estate

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/nomenclature"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

func TestCheckBatch(t *testing.T) {
	t.Parallel()
	for n, ok := range map[int]bool{-1: false, 0: false, 1: true, DefaultBatch: true, MaxBatch: true, MaxBatch + 1: false} {
		if err := CheckBatch(n); (err == nil) != ok {
			t.Errorf("CheckBatch(%d) = %v, want ok %v", n, err, ok)
		}
	}
}

// The selection of a ranking imports what it ranks and nothing else, as a
// file selection.Load reads back, in the ranking's order of tiers, with the
// defaults leaving out the rest.
func TestSelectionOfTheRanking(t *testing.T) {
	t.Parallel()
	full := fixtureReport(t, Options{})
	if len(full.Ranking) < 4 {
		t.Fatalf("the fixture ranks %d resources, too few for this test", len(full.Ranking))
	}
	picked := fixtureReport(t, Options{Top: 3})
	f := picked.Selection()

	if f.Version != selection.Version || f.Defaults.Include {
		t.Errorf("version %d, defaults %+v: want a file that leaves out what it doesn't name", f.Version, f.Defaults)
	}
	var want []selection.Resource
	for _, x := range full.Ranking[:3] {
		want = append(want, selection.Resource{Type: x.Type, ID: x.ID, Scope: x.Scope, Include: true, Note: SelectionNote})
	}
	if !reflect.DeepEqual(f.Resources, want) {
		t.Errorf("resources %+v, want the first 3 of the ranking %+v", f.Resources, want)
	}

	// Saved and loaded, nothing but those entries, with no name, tag or
	// reason of the resources.
	path := filepath.Join(t.TempDir(), "picked.yaml")
	if err := f.Save(path); err != nil {
		t.Fatal(err)
	}
	back, err := selection.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(back.Resources) != 3 || back.Defaults.Include {
		t.Errorf("read back %+v", back)
	}
	for _, r := range back.Resources {
		if !r.Include || r.Note != SelectionNote || r.Name != "" || r.Tags != nil || r.Reason != "" || r.Service != "" {
			t.Errorf("entry %+v", r)
		}
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "include: false") || strings.Count(string(content), "note: from estate ranking") != 3 {
		t.Errorf("the file:\n%s", content)
	}

	// The same ranking writes the same file.
	again := filepath.Join(t.TempDir(), "again.yaml")
	if err := fixtureReport(t, Options{Top: 3}).Selection().Save(again); err != nil {
		t.Fatal(err)
	}
	if other, _ := os.ReadFile(again); string(other) != string(content) {
		t.Errorf("two runs differ:\n%s\n%s", content, other)
	}
}

// A ranking of one scope takes nothing of the others.
func TestSelectionOfAScope(t *testing.T) {
	t.Parallel()
	f := fixtureReport(t, Options{Scopes: []string{"aws/123456789012/global"}, Top: MaxBatch}).Selection()
	if len(f.Resources) == 0 {
		t.Fatal("nothing selected")
	}
	for _, r := range f.Resources {
		if r.Scope != "aws/123456789012/global" {
			t.Errorf("%+v is of another scope", r)
		}
	}
}

func TestSelectionOfNothing(t *testing.T) {
	t.Parallel()
	if f := fixtureReport(t, Options{Scopes: []string{"nothing/*"}, Top: 5}).Selection(); len(f.Resources) != 0 {
		t.Errorf("resources %+v", f.Resources)
	}
}

func TestSelectionKeepsTheNamingConvention(t *testing.T) {
	t.Parallel()
	in := &Input{
		Entries: []selection.Resource{{Type: "aws_s3_bucket", ID: "logs", Scope: "aws/123456789012/eu-west-2", Include: true}},
		Naming:  &nomenclature.Policy{Preset: nomenclature.StringList{"azure-caf"}},
	}
	f := Build(in, Options{Top: DefaultBatch}).Selection()
	if f.Naming != in.Naming {
		t.Errorf("naming %+v, want the ranked file's %+v", f.Naming, in.Naming)
	}
}
