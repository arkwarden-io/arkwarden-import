// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
)

// engineCommand is a command that imports with the real steps, listing
// through the services provider, into out.
func engineCommand(options Options) Command {
	cmd := fakeCommand(options, oneScope([]Call{{Provider: &servicesProvider{}, Options: options, Settings: testSettings{"eu-west-2"}}}), callSteps{})
	return cmd
}

// reportOf reads the report an import wrote into out.
func reportOf(t *testing.T, out string) report.Report {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(out, report.Dir, "report.json"))
	if err != nil {
		t.Fatalf("no report: %v", err)
	}
	var rep report.Report
	if err := json.Unmarshal(content, &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

// An engine that can't be found or run is an import that couldn't run
// (exit 2, docs/output.md), not one that left resources out (exit 1, or 3
// with --allow-partial, which a script reads as "the output has the
// rest"). It is found before anything is listed, and says how to name
// another.
func TestImportWithoutAnEngineCouldNotRun(t *testing.T) {
	for _, allowPartial := range []bool{false, true} {
		t.Run(map[bool]string{false: "default", true: "allow partial"}[allowPartial], func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "out")
			options := Options{Out: out, Mode: ModeAll, AllowPartial: allowPartial, TerraformPath: "/nonexistent/terraform"}
			run := NewRun()
			listed := false
			run.tools = &callTools{findBinary: func(_ context.Context, _ tfrun.Binary, explicit, _ string) (string, error) {
				return "", errors.New("terraform at " + explicit + ": no such file")
			}}
			cmd := engineCommand(options)
			cmd.steps = callSteps{}
			plan := cmd.Plan
			cmd.Plan = func(ctx context.Context, o Options) (Plan, error) {
				p, err := plan(ctx, o)
				p.Calls = func(string) []Call { listed = true; return nil }
				return p, err
			}
			err := run.Do(func() error { return run.Import(t.Context(), cmd) })
			if got := ExitCode(err); got != report.ExitCouldNotRun {
				t.Fatalf("exit %d (%v), want %d", got, err, report.ExitCouldNotRun)
			}
			for _, want := range []string{"no such file", "--terraform-path"} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("the error does not say %q: %v", want, err)
				}
			}
			if listed {
				t.Error("the import went on to its calls without an engine")
			}
			if rep := reportOf(t, out); rep.ExitCode != report.ExitCouldNotRun {
				t.Errorf("report.json says exit code %d, want %d", rep.ExitCode, report.ExitCouldNotRun)
			}
		})
	}
}

// A selection file that can't be read stops the import with exit 2, and
// still writes the report that says so, as docs/output.md promises, so that
// an earlier run's report in the same output isn't taken for this run's.
func TestImportWithAnUnreadableSelectionWritesItsReport(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	bad := filepath.Join(dir, "selection.yaml")
	if err := os.WriteFile(bad, []byte("version: 1\nresources: [unclosed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	options := Options{Out: out, Mode: ModeSelection, Selection: bad}
	run := NewRun()
	err := run.Do(func() error { return run.Import(t.Context(), engineCommand(options)) })
	if got := ExitCode(err); got != report.ExitCouldNotRun {
		t.Fatalf("exit %d (%v), want %d", got, err, report.ExitCouldNotRun)
	}
	if !strings.Contains(err.Error(), "selection.yaml") {
		t.Errorf("the error does not name the file: %v", err)
	}
	rep := reportOf(t, out)
	if rep.ExitCode != report.ExitCouldNotRun || len(rep.Failures) == 0 {
		t.Errorf("report.json: exit code %d, failures %q; want %d and the error", rep.ExitCode, rep.Failures, report.ExitCouldNotRun)
	}
}

// --check reads the same file and writes nothing, whatever it finds.
func TestCheckWithAnUnreadableSelectionWritesNoReport(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out")
	bad := filepath.Join(dir, "selection.yaml")
	if err := os.WriteFile(bad, []byte("version: 1\nresources: [unclosed\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := engineCommand(Options{Out: out, Mode: ModeSelection, Selection: bad})
	cmd.CheckOnly = true
	run := NewRun()
	if err := run.Do(func() error { return run.Import(t.Context(), cmd) }); ExitCode(err) != report.ExitCouldNotRun {
		t.Fatalf("exit %d (%v), want %d", ExitCode(err), err, report.ExitCouldNotRun)
	}
	if _, err := os.Stat(out); err == nil {
		t.Errorf("--check created %s", out)
	}
}

// An import in which `terraform init` failed in every root imported
// nothing: it couldn't run (exit 2, with or without --allow-partial:
// docs/output.md), and says what to check, as there is no root to show
// whether the engine or the registry is at fault.
func TestInitFailingInEveryRootCouldNotRun(t *testing.T) {
	initFailed := []report.Directory{
		{Path: "a", Error: "terraform init: exit status 1: no such host"},
		{Path: "b", Error: "terraform init: exit status 1: no such host"},
	}
	for _, allowPartial := range []bool{false, true} {
		err := initFailedEverywhere(checkFailures([]error{errors.New("a: terraform init: no such host")}, allowPartial), initFailed)
		if got := ExitCode(err); got != report.ExitCouldNotRun {
			t.Errorf("allow partial %v: exit %d, want %d", allowPartial, got, report.ExitCouldNotRun)
		}
		if !strings.Contains(err.Error(), "--terraform-path") || !strings.Contains(err.Error(), "no such host") {
			t.Errorf("allow partial %v: the error does not name --terraform-path and keep the cause: %v", allowPartial, err)
		}
	}

	// A root that failed another way, or one that was written, says nothing more.
	for name, dirs := range map[string][]report.Directory{
		"one root failed to plan": {{Path: "a", Error: "terraform init: no such host"}, {Path: "b", Error: "terraform plan: boom"}},
		"one root was written":    {{Path: "a", Error: "terraform init: no such host"}, {Path: "b"}},
		"no roots":                nil,
	} {
		err := initFailedEverywhere(checkFailures([]error{errors.New("a: failed")}, false), dirs)
		if strings.Contains(err.Error(), "--terraform-path") {
			t.Errorf("%s: the hint is given: %v", name, err)
		}
		if got := ExitCode(err); got != report.ExitIncomplete {
			t.Errorf("%s: exit %d, want %d", name, got, report.ExitIncomplete)
		}
	}
	if err := initFailedEverywhere(nil, []report.Directory{{Error: "terraform init: x"}}); err != nil {
		t.Errorf("no failure, error %v", err)
	}
}
