// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package action

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// estateBinary stands in for arkwarden-import estate: it logs its arguments
// to $FAKE_ARGS_LOG and prints a Markdown ranking, or fails.
const estateBinary = `#!/usr/bin/env bash
printf '%s\n' "$*" >> "$FAKE_ARGS_LOG"
if [[ -n "$FAKE_FAIL" ]]; then echo "no selection file: run discover first" >&2; exit 1; fi
printf '# Unmanaged estate\n\nthe ranking\n'
`

func runEstateSummary(t *testing.T, env map[string]string) (dir, out string, err error) {
	t.Helper()
	log := filepath.Join(t.TempDir(), "args")
	vars := map[string]string{"SELECTION_FILE": "selection.yaml", "FAKE_ARGS_LOG": log}
	for k, v := range env {
		vars[k] = v
	}
	dir, out, err = runStep(t, "Estate summary", estateBinary, nil, vars)
	if content, readErr := os.ReadFile(log); readErr == nil {
		out += "\nargs: " + string(content)
	}
	return dir, out, err
}

// The summary has the ranking estate prints, of the output directory and the
// selection file discover wrote, and nothing else.
func TestEstateSummaryStep(t *testing.T) {
	dir, out, err := runEstateSummary(t, nil)
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(out, "args: estate --out=out --selection=selection.yaml\n") {
		t.Errorf("arguments:\n%s", out)
	}
	summary, err := os.ReadFile(filepath.Join(dir, "summary"))
	if err != nil || string(summary) != "# Unmanaged estate\n\nthe ranking\n" {
		t.Errorf("job summary %q: %v", summary, err)
	}
}

// A ranking that can't be made is a warning, and the run goes on, with
// nothing added to the summary.
func TestEstateSummaryStepFailureIsAWarning(t *testing.T) {
	dir, out, err := runEstateSummary(t, map[string]string{"FAKE_FAIL": "1"})
	if err != nil {
		t.Fatalf("the step failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, "::warning::estate-summary: no selection file") {
		t.Errorf("no warning:\n%s", out)
	}
	if summary, _ := os.ReadFile(filepath.Join(dir, "summary")); len(summary) != 0 {
		t.Errorf("job summary %q", summary)
	}
}

// It runs only after discover wrote a selection file, when asked, and not
// when the run was cancelled.
func TestEstateSummaryStepCondition(t *testing.T) {
	data, err := os.ReadFile("../action.yml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Inputs map[string]struct {
			Default string `yaml:"default"`
		} `yaml:"inputs"`
		Runs struct {
			Steps []struct {
				Name string `yaml:"name"`
				If   string `yaml:"if"`
			} `yaml:"steps"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Inputs["estate-summary"].Default != "false" {
		t.Errorf("estate-summary defaults to %q, want false", doc.Inputs["estate-summary"].Default)
	}
	for _, step := range doc.Runs.Steps {
		if step.Name != "Estate summary" {
			continue
		}
		for _, want := range []string{"!cancelled()", "inputs.estate-summary == 'true'", "steps.discover.outputs.selection-file != ''"} {
			if !strings.Contains(step.If, want) {
				t.Errorf("the step's condition %q lacks %s", step.If, want)
			}
		}
		return
	}
	t.Error("no Estate summary step")
}
