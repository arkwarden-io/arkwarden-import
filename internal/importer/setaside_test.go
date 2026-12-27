// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/envmerge"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// refusedStack is the stack app of dev and prod under out, merged, its
// merged root edited since, to which an incremental import then added
// fake_thing.new in dev, and refused to merge it. It returns the merge
// phase of the next incremental import, which finds nothing new, and the
// members it has, whose roots are set aside.
func refusedStack(t *testing.T, out string, f *fakeEngine) (*mergePhase, string, []mergeMember) {
	t.Helper()
	p, stack, members := stackMembers(t, out, f, "dev", "prod")
	// As the engine does, the merge says what the merged root imports.
	tools := p.tools
	merge := tools.merge
	tools.merge = func(ctx context.Context, dir string, roots []envmerge.MergeRoot, opts envmerge.MergeOptions) (*envmerge.MergeResult, error) {
		result, err := merge(ctx, dir, roots, opts)
		for i := range result.Environments {
			env := &result.Environments[i]
			env.Imports = map[string]string{"fake_thing." + env.Env: "id-" + env.Env}
			if env.Env == "dev" && slices.Contains(roots[i].Isolated, "fake_thing.new") {
				env.Imports["fake_thing.new"] = "id-new"
			}
		}
		return result, err
	}
	for i, m := range members {
		members[i].result = &engine.Result{Addresses: []engine.Managed{{Type: "fake_thing", ID: "id-" + m.env, Address: "fake_thing." + m.env}}}
	}
	if err := p.mergeStack(t.Context(), stack, members); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(stack, "main.tf"), "# mine\n")
	members[0].result.Addresses = append(members[0].result.Addresses, engine.Managed{Type: "fake_thing", ID: "id-new", Address: "fake_thing.new"})
	for i := range members {
		members[i].premerged = true
	}
	members[0].fingerprint += "-new"
	first := slices.Clone(members)
	first[0].isolated = []string{"fake_thing.new"}
	nextRun(p)
	if err := p.mergeStack(t.Context(), stack, first); err != nil {
		t.Fatal(err)
	}
	checkWaits(t, p)
	nextRun(p)
	return p, stack, members
}

// nextRun makes p the merge phase of another incremental import.
func nextRun(p *mergePhase) {
	p.incremental = true
	p.report = &report.Report{}
	p.fail = p.report.AddFailure
}

// checkWaits checks that p failed, naming what waits.
func checkWaits(t *testing.T, p *mergePhase) {
	t.Helper()
	if got := strings.Join(p.report.Failures, "\n"); !strings.Contains(got, "dev: fake_thing.new") || !strings.Contains(got, "main.tf") {
		t.Errorf("failures %q, want one naming what waits and main.tf", got)
	}
}

// What an earlier incremental import added, which the merged root doesn't
// import, isn't forgotten by the next, which finds it in the root.
func TestMergeStackMergesWhatStillWaits(t *testing.T) {
	t.Run("edit kept", func(t *testing.T) {
		out := t.TempDir()
		f := &fakeEngine{}
		p, stack, members := refusedStack(t, out, f)
		if err := p.mergeStack(t.Context(), stack, members); err != nil {
			t.Fatal(err)
		}
		checkWaits(t, p)
	})
	t.Run("edit removed", func(t *testing.T) {
		out := t.TempDir()
		f := &fakeEngine{}
		p, stack, members := refusedStack(t, out, f)
		writeFile(t, filepath.Join(stack, "main.tf"), "# merged\n")
		if err := p.mergeStack(t.Context(), stack, members); err != nil {
			t.Fatal(err)
		}
		if len(p.report.Failures) != 0 || len(f.merged) != 2 || !slices.Equal(f.merged[1][0].Isolated, []string{"fake_thing.new"}) {
			t.Errorf("failures %v, merged %d times, want dev's new resource merged", p.report.Failures, len(f.merged))
		}
	})
	t.Run("after a run without prod", func(t *testing.T) {
		out := t.TempDir()
		f := &fakeEngine{}
		p, stack, members := refusedStack(t, out, f)
		// prod can't be restored: its members record no scope here.
		if err := p.mergeStack(t.Context(), stack, members[:1]); err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(p.report.Failures, "\n"); !strings.Contains(got, "not prod") || !strings.Contains(got, "dev: fake_thing.new") {
			t.Errorf("failures %q, want one naming what waits", got)
		}
		nextRun(p)
		if err := p.mergeStack(t.Context(), stack, members); err != nil {
			t.Fatal(err)
		}
		checkWaits(t, p)
	})
}

// --resume refuses a merged root's environment whose resources or options
// have changed, rather than generating it over earlier hand edits.
func TestDecideRootResumeKeepsAMergedRoot(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	dir := filepath.Join(out, "dev", "app")
	writeRootFiles(t, dir, map[string]string{rootfile.VersionsFileName: "terraform {}\n", "sqs.tf": "# mine\n"})
	if err := saveCheckpoint(out, dir, "fp", &engine.Result{}); err != nil {
		t.Fatal(err)
	}
	if err := setAside(out, dir); err != nil {
		t.Fatal(err)
	}
	c := &listedCall{options: Options{Out: out, Resume: true}}
	d, err := c.decideRoot(dir, "changed")
	if err != nil {
		t.Fatal(err)
	}
	if d.mode != rootRefused || !strings.Contains(d.reason.Error(), dir) || !strings.Contains(d.reason.Error(), "--regenerate") {
		t.Errorf("mode %d, reason %v, want a refusal", d.mode, d.reason)
	}
}

// Bringing a set-aside root back, and setting it aside again, leave the
// user's files and directories where they are; one in the way refuses the
// root and is named.
func TestRestoreRootKeepsTheUsersFiles(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	dir := filepath.Join(out, "dev", "app")
	writeRootFiles(t, dir, map[string]string{rootfile.VersionsFileName: "terraform {}\n", "sqs.tf": "# queues\n", "README.md": "# root\n"})
	if err := setAside(out, dir); err != nil {
		t.Fatal(err)
	}
	writeRootFiles(t, filepath.Join(dir, "templates"), map[string]string{"a.tpl": "a"})
	writeRootFiles(t, dir, map[string]string{"notes.txt": "mine"})
	mine, err := userFiles(premergeDir(out, dir), dir)
	if err != nil || !slices.Equal(mine, []string{"notes.txt"}) {
		t.Fatalf("the user's files: %v, %v", mine, err)
	}
	if err := restoreRoot(premergeDir(out, dir), dir); err != nil {
		t.Fatal(err)
	}
	if err := setAside(out, dir, mine...); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"notes.txt", filepath.Join("templates", "a.tpl")} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s is gone: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(premergeDir(out, dir), "notes.txt")); err == nil {
		t.Errorf("the user's file is set aside")
	}

	writeRootFiles(t, dir, map[string]string{"README.md": "# mine\n"})
	if err := restoreRoot(premergeDir(out, dir), dir); err == nil || !strings.Contains(err.Error(), "README.md") {
		t.Errorf("restoring over README.md: %v", err)
	}
	c := &listedCall{options: Options{Out: out, Roots: RootsIncremental}}
	d, err := c.decideRoot(dir, "fp")
	if err != nil {
		t.Fatal(err)
	}
	if d.mode != rootRefused || d.restore || !strings.Contains(d.reason.Error(), "README.md") {
		t.Errorf("mode %d, restore %v, reason %v, want a refusal", d.mode, d.restore, d.reason)
	}
	if content, err := os.ReadFile(filepath.Join(dir, "README.md")); err != nil || string(content) != "# mine\n" {
		t.Errorf("README.md: %q, %v", content, err)
	}
}

// A successful merge leaves what the user put in a set-aside environment's
// directory.
func TestMergeStackLeavesTheUsersFiles(t *testing.T) {
	out := t.TempDir()
	f := &fakeEngine{}
	p, stack, members := stackMembers(t, out, f, "dev", "prod")
	if err := p.mergeStack(t.Context(), stack, members); err != nil {
		t.Fatal(err)
	}
	writeRootFiles(t, members[0].dir, map[string]string{"notes.txt": "mine"})
	for i := range members {
		members[i].premerged = true
		members[i].fingerprint += "-again"
	}
	if err := p.mergeStack(t.Context(), stack, members); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(members[0].dir, "notes.txt")); err != nil {
		t.Errorf("notes.txt is gone: %v", err)
	}
}

// An incremental import into a set-aside root, which it brings back and
// sets aside again, leaves what the user put in its directory.
func TestListCallIncrementalLeavesTheUsersFiles(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	options := pathOptions(out, &fakeEngine{}, "alpha")
	options.Layout = "{out}/{provider}/all/"
	importPath(t, options)
	dir := filepath.Join(out, "fake", "all")
	// With a resource, which --incremental adds beside.
	writeFile(t, filepath.Join(dir, rootfile.GeneratedFileName), "resource \"fake_thing\" \"alpha\" {}\n")
	if err := setAside(out, dir); err != nil {
		t.Fatal(err)
	}
	writeRootFiles(t, filepath.Join(dir, "templates"), map[string]string{"a.tpl": "a"})
	writeRootFiles(t, dir, map[string]string{"notes.txt": "mine"})

	options = pathOptions(out, &fakeEngine{}, "alpha", "beta")
	options.Layout, options.Roots = "{out}/{provider}/all/", RootsIncremental
	if run := importPath(t, options); len(run.failures) != 0 {
		t.Fatalf("failures %v", run.failures)
	}
	for _, name := range []string{"notes.txt", filepath.Join("templates", "a.tpl")} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s is gone: %v", name, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, rootfile.ReadmeFileName)); err == nil {
		t.Errorf("the root isn't set aside again")
	}
}
