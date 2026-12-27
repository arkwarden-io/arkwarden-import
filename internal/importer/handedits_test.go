// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/config"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/incremental"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

var testBackend = &config.Backend{S3: &config.S3{Bucket: "state", Region: "eu-west-2"}}

// A hand edit of any file an import writes is kept, or named, by --resume,
// --incremental and --regenerate.
func TestHandEditsAreKeptOrNamed(t *testing.T) {
	const mine = "# mine\n"
	extra := []string{rootfile.ProvidersFileName, "fake_thing.tf", rootfile.LocalsFileName, hclfile.VariablesFileName, rootfile.DataFileName, rootfile.MovesFileName, incremental.AddedFileName(3), rootfile.RejectedFileName, rootfile.ReadmeFileName}
	rootFileNames := append([]string{rootfile.VersionsFileName, rootfile.GeneratedFileName, rootfile.ImportsFileName, BackendFileName}, extra...)
	modes := []string{"resume", "incremental", "regenerate"}
	for _, mode := range modes {
		for _, name := range rootFileNames {
			t.Run(mode+"/"+name, func(t *testing.T) {
				out := filepath.Join(t.TempDir(), "out")
				options := pathOptions(out, &fakeEngine{extra: extra}, "alpha")
				options.Layout, options.backend = "{out}/{provider}/all/", testBackend
				importPath(t, options)
				path := filepath.Join(out, "fake", "all", name)
				// A resource, for --incremental to add to the root.
				writeFile(t, filepath.Join(out, "fake", "all", "own.tf"), "resource \"fake_thing\" \"own\" {}\n")
				writeFile(t, path, mine)

				options.engine = &fakeEngine{extra: extra}
				switch mode {
				case "resume":
					options.Resume = true
				case "incremental":
					options.Roots, options.Services = RootsIncremental, []string{"alpha", "beta"}
				case "regenerate":
					options.Roots = RootsRegenerate
				}
				run := importPath(t, options)
				if len(run.failures) != 0 {
					t.Fatalf("failures %v", run.failures)
				}
				content, err := os.ReadFile(path)
				kept := err == nil && strings.HasPrefix(string(content), mine)
				var warnings []string
				for _, d := range run.report.Directories {
					warnings = append(warnings, d.Warnings...)
				}
				named := strings.Contains(strings.Join(append(warnings, run.report.Warnings...), "\n"), name)
				switch {
				case mode == "resume" && (!kept || !named):
					t.Errorf("content %q, warnings %q, want it kept and named", content, warnings)
				case mode == "incremental" && !kept:
					t.Errorf("content %q, want it kept", content)
				case !kept && !named:
					t.Errorf("content %q, warnings %q, want it kept or named", content, warnings)
				}
			})
		}
	}

	// A root its environments share, merged again with something new.
	values := hclfile.EnvVarsPath("dev")
	mergedFileNames := []string{"main.tf", values, hclfile.BackendConfigPath("dev"), rootfile.ReadmeFileName}
	for _, mode := range modes {
		for _, name := range mergedFileNames {
			t.Run("merged/"+mode+"/"+name, func(t *testing.T) {
				out := t.TempDir()
				f := &fakeEngine{mergedFiles: mergedFileNames}
				p, stack, members := stackMembers(t, out, f, "dev", "prod")
				if err := p.mergeStack(t.Context(), stack, members); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(stack, filepath.FromSlash(name))
				writeFile(t, path, mine)
				for i, m := range members {
					writeRootFiles(t, m.dir, map[string]string{rootfile.VersionsFileName: "terraform {}\n"})
					members[i].fingerprint += "-again"
					if mode == "incremental" {
						members[i].isolated = []string{"fake_thing.new"}
					}
				}
				p.incremental, p.resume, p.regenerate = mode == "incremental", mode == "resume", mode == "regenerate"
				p.report = &report.Report{}
				p.fail = p.report.AddFailure
				if err := p.mergeStack(t.Context(), stack, members); err != nil {
					t.Fatal(err)
				}
				content, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				said := strings.Join(append(p.report.Failures, p.report.Warnings...), "\n")
				if mode != "regenerate" && string(content) != mine {
					t.Errorf("the hand edit is gone: %q", content)
				}
				if !strings.Contains(said, name) || !strings.Contains(said, "--regenerate") {
					t.Errorf("said %q, want %s and --regenerate named", said, name)
				}
			})
		}
	}
}

// A backend.tf no import wrote stays with --regenerate, also where the
// configuration has no backend.
func TestRegenerateKeepsABackendTheImportDidNotWrite(t *testing.T) {
	for name, backend := range map[string]*config.Backend{"no backend": nil, "backend": testBackend} {
		t.Run(name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out")
			options := pathOptions(out, &fakeEngine{}, "alpha")
			importPath(t, options)
			path := filepath.Join(out, "fake", "alpha", BackendFileName)
			writeFile(t, path, "# mine\n")

			// Twice: regenerating doesn't take it as the import's.
			for range 2 {
				options.engine, options.backend, options.Roots = &fakeEngine{}, backend, RootsRegenerate
				run := importPath(t, options)
				if content, err := os.ReadFile(path); err != nil || string(content) != "# mine\n" {
					t.Fatalf("backend.tf %q, %v", content, err)
				}
				d := run.report.Directories
				if backend != nil && (len(d) != 1 || !strings.Contains(strings.Join(d[0].Warnings, "\n"), BackendFileName)) {
					t.Errorf("directories %+v, want backend.tf named", d)
				}
			}
			// A generation that fails leaves it too.
			options.engine = &fakeEngine{fail: "alpha"}
			importPath(t, options)
			if content, err := os.ReadFile(path); err != nil || string(content) != "# mine\n" {
				t.Fatalf("after a failed generation: %q, %v", content, err)
			}
		})
	}
}

// --resume refuses a root whose checkpoint it can't read, rather than
// generate over what may be a finished root's hand edits.
func TestResumeRefusesAnUnreadableCheckpoint(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	importPath(t, pathOptions(out, &fakeEngine{}, "alpha"))
	dir := filepath.Join(out, "fake", "alpha")
	writeFile(t, filepath.Join(dir, rootfile.GeneratedFileName), "# mine\n")
	writeFile(t, rootCheckpoints.path(out, dir), "<<<<<<< ours\n")

	f := &fakeEngine{}
	options := pathOptions(out, f, "alpha")
	options.Resume = true
	run := importPath(t, options)
	if len(f.generated) != 0 || len(run.failures) != 1 {
		t.Fatalf("generated %v, failures %v, want the root refused", f.generated, run.failures)
	}
	for _, want := range []string{rootCheckpoints.path(out, dir), "--regenerate"} {
		if !strings.Contains(run.failures[0].Error(), want) {
			t.Errorf("failure %v, want it to name %s", run.failures[0], want)
		}
	}
}

// Generating a root its stack's merge set aside again removes what the user
// added to it: it is named, and a copy is kept.
func TestRegenerateNamesAddedFilesOfAMergedRoot(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	dir := mergedRoot(t, out, "alpha")
	for _, name := range []string{"mine.tf", "notes.txt"} {
		writeFile(t, filepath.Join(premergeDir(out, dir), name), "# mine\n")
	}

	options := pathOptions(out, &fakeEngine{}, "alpha")
	options.Layout, options.Roots = "{out}/{provider}/all/", RootsRegenerate
	run := importPath(t, options)
	d := run.report.Directories
	if len(d) != 1 {
		t.Fatalf("directories %+v", d)
	}
	for _, name := range []string{"mine.tf", "notes.txt"} {
		if !strings.Contains(strings.Join(d[0].Warnings, "\n"), name) {
			t.Errorf("warnings %q, want %s named", d[0].Warnings, name)
		}
		if content, err := os.ReadFile(filepath.Join(out, CheckpointDir, "replaced", "fake", "all", name)); err != nil || string(content) != "# mine\n" {
			t.Errorf("no copy of %s: %q, %v", name, content, err)
		}
	}
}

// A root whose every resource was rejected has nothing to add to, so
// --incremental generates it again, but not over an edited rejected.hcl.
func TestIncrementalKeepsEditedRejectedOfRootWithoutResources(t *testing.T) {
	const mine = "# half repaired\n"
	for _, edited := range []bool{true, false} {
		out := filepath.Join(t.TempDir(), "out")
		extra := []string{rootfile.RejectedFileName}
		options := pathOptions(out, &fakeEngine{extra: extra}, "alpha")
		options.Layout = "{out}/{provider}/all/"
		importPath(t, options)
		path := filepath.Join(out, "fake", "all", rootfile.RejectedFileName)
		if edited {
			writeFile(t, path, mine)
		}

		options.engine, options.Roots = &fakeEngine{extra: extra}, RootsIncremental
		run := importPath(t, options)

		if !edited {
			if len(run.failures) != 0 {
				t.Errorf("unedited: failures %v", run.failures)
			}
			continue
		}
		if content, err := os.ReadFile(path); err != nil || string(content) != mine {
			t.Errorf("content %q, %v, want the edit kept", content, err)
		}
		if got := errorText(run.failures); !strings.Contains(got, rootfile.RejectedFileName) || !strings.Contains(got, "--regenerate") {
			t.Errorf("failures %q, want one that names the file and what to do", got)
		}
	}
}

// Where the checkpoint can't be read, nothing says whether rejected.hcl was
// edited, so --incremental leaves the root as it is.
func TestIncrementalRefusesUnreadableCheckpointOfRootWithoutResources(t *testing.T) {
	const mine = "# half repaired\n"
	out := filepath.Join(t.TempDir(), "out")
	extra := []string{rootfile.RejectedFileName}
	options := pathOptions(out, &fakeEngine{extra: extra}, "alpha")
	options.Layout = "{out}/{provider}/all/"
	importPath(t, options)
	dir := filepath.Join(out, "fake", "all")
	path := filepath.Join(dir, rootfile.RejectedFileName)
	writeFile(t, path, mine)
	writeFile(t, rootCheckpoints.path(out, dir), "<<<<<<< HEAD\n")

	options.engine, options.Roots = &fakeEngine{extra: extra}, RootsIncremental
	run := importPath(t, options)

	if content, err := os.ReadFile(path); err != nil || string(content) != mine {
		t.Errorf("content %q, %v, want the edit kept", content, err)
	}
	if got := errorText(run.failures); !strings.Contains(got, "--regenerate") {
		t.Errorf("failures %q, want one that says what to do", got)
	}
}
