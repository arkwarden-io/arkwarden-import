// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
)

// rejectedRoot imports alpha and beta into one root, then records, as if
// Terraform had rejected them, the resources of ids as left out: they are
// in the root's rejected.hcl, not in its import blocks. It returns the
// options of an --incremental import of those services and gamma.
func rejectedRoot(t *testing.T, ids ...string) (pathImport, *fakeEngine) {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out")
	f := &fakeEngine{}
	options := pathOptions(out, f, "alpha", "beta")
	options.Layout = "{out}/{provider}/all/"
	importPath(t, options)
	dir := filepath.Join(out, "fake", "all")
	c, err := rootCheckpoints.read(out, dir)
	if err != nil || c == nil || c.Result == nil {
		t.Fatalf("no checkpoint: %+v, %v", c, err)
	}
	result := *c.Result
	result.Imported = nil
	result.Addresses = nil
	var generated strings.Builder
	for _, m := range c.Result.Addresses {
		if slices.Contains(ids, m.ID) {
			result.Rejected = append(result.Rejected, engine.Rejection{Address: m.Address, ID: m.ID, Errors: []string{"AccessDenied"}})
			continue
		}
		generated.WriteString("resource \"" + m.Type + "\" \"" + strings.TrimPrefix(m.Address, m.Type+".") + "\" {}\n")
		result.Addresses = append(result.Addresses, m)
		result.Imported = append(result.Imported, rootfile.Import{Type: m.Type, Name: strings.TrimPrefix(m.Address, m.Type+"."), ID: m.ID})
	}
	// A root with a resource block is added to.
	writeFile(t, filepath.Join(dir, rootfile.GeneratedFileName), generated.String())
	if err := saveCheckpoint(out, dir, c.Fingerprint, &result); err != nil {
		t.Fatal(err)
	}
	options.Services = []string{"alpha", "beta", "gamma"}
	options.Roots = RootsIncremental
	return options, f
}

// Every listed resource ends with an outcome in the report, so that none
// is left out silently: imported, excluded, left out, skipped or failed.
// A resource an earlier import left out, which --incremental doesn't try
// again, is left out still, and fails the import.
func TestIncrementalGivesEveryListedResourceAnOutcome(t *testing.T) {
	options, f := rejectedRoot(t, "id-beta")

	run := importPath(t, options)
	run.report.Finish(run.discovered, run.failed, false)

	var added, leftOut []string
	for _, imp := range f.added["all"] {
		added = append(added, imp.ID)
	}
	for _, d := range run.report.Directories {
		for _, res := range d.LeftOut {
			leftOut = append(leftOut, res.ID)
		}
	}
	if !slices.Equal(added, []string{"id-gamma"}) || !slices.Equal(leftOut, []string{"id-beta"}) {
		t.Errorf("added %v, left out %v", added, leftOut)
	}
	total := run.report.Totals
	if got := total.Imported + total.Excluded + total.LeftOut + total.Skipped + total.Failed; total.Discovered != 3 || got != total.Discovered {
		t.Errorf("not every listed resource has an outcome: %+v", total)
	}
	if run.report.ExitCode == 0 {
		t.Error("exit code 0, with a resource left out")
	}
	if failures := errorText(run.failures); !strings.Contains(failures, rootfile.RejectedFileName) {
		t.Errorf("no failure names %s: %s", rootfile.RejectedFileName, failures)
	}
}

// A resource the user moved back into the root, its import block deleted
// since, is in the root, not left out.
func TestStillLeftOut(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, rootfile.GeneratedFileName), "resource \"fake_thing\" \"back\" {}\nresource \"fake_thing\" \"new\" {}\n")
	previous := &engine.Result{
		Imported: []rootfile.Import{{Type: "fake_thing", Name: "new", ID: "id-new"}},
		Rejected: []engine.Rejection{
			{Address: "fake_thing.back", ID: "id-back"},
			// A later addition took this one's address.
			{Address: "fake_thing.new", ID: "id-old"},
			{Address: "fake_thing.out", ID: "id-out"},
		},
	}

	left, err := stillLeftOut(dir, previous)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, rej := range left {
		ids = append(ids, rej.ID)
	}
	slices.Sort(ids)
	if !slices.Equal(ids, []string{"id-old", "id-out"}) {
		t.Errorf("left out %v", ids)
	}
}

// With nothing new, what an earlier import left out is still left out.
func TestIncrementalWithNothingNewReportsWhatIsLeftOut(t *testing.T) {
	options, _ := rejectedRoot(t, "id-beta")
	options.Services = []string{"alpha", "beta"}

	run := importPath(t, options)
	run.report.Finish(run.discovered, run.failed, false)

	if run.report.Totals.LeftOut != 1 || run.report.ExitCode == 0 {
		t.Errorf("want one left out and a failing exit code, got %+v, exit %d", run.report.Totals, run.report.ExitCode)
	}
}

func errorText(errs []error) string {
	var b strings.Builder
	for _, err := range errs {
		b.WriteString("\n" + err.Error())
	}
	return b.String()
}
