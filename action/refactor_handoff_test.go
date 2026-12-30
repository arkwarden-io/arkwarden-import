// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package action

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// checkInputsWith runs the Check inputs step's script of action.yml with the
// inputs of a pull request import and the changes of env, as the other
// input checks do.
func checkInputsWith(t *testing.T, env map[string]string) (string, error) {
	t.Helper()
	script, stepEnv := stepOf(t, "Check inputs")
	actionPath, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	vars := map[string]string{
		"VERSION": "v0.1.0", "IMPORT": "true", "DISCOVER": "false", "VERIFY": "false", "INCREMENTAL": "true",
		"ALLOW_PARTIAL": "false", "DRIFT": "off", "PULL_REQUEST": "true", "COMMIT": "false", "OUT": "infrastructure",
		"DROP_TAGS": "false", "HASH_IDS": "false", "DROP_ADDRESSES": "false", "OPTIONAL": "false",
		"CHECK_PUBLIC_ACCESS": "false", "SIGN_EVIDENCE": "false", "DIAGRAM": "false", "ESTATE_SUMMARY": "false", "REFACTOR_STAGE": "tidy",
		"ALLOW_UNTRUSTED_EVENT": "false",
	}
	for k, v := range env {
		vars[k] = v
	}
	cmdEnv := []string{"PATH=" + os.Getenv("PATH"), "GITHUB_ACTION_PATH=" + actionPath, "RUNNER_TEMP=" + t.TempDir()}
	for k, v := range vars {
		if _, ok := stepEnv[k]; !ok {
			t.Fatalf("the Check inputs step has no variable %s", k)
		}
		cmdEnv = append(cmdEnv, k+"="+v)
	}
	cmd := exec.CommandContext(t.Context(), "bash", "-c", script)
	cmd.Dir = t.TempDir()
	cmd.Env = cmdEnv
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	return out.String(), err
}

// The hand-off is off by default, and refused where there is no pull request
// to hand off or the workflow isn't a plain file name.
func TestCheckInputsRefactorHandoff(t *testing.T) {
	for _, tt := range []struct {
		name string
		env  map[string]string
		want string // empty: passes
	}{
		{"off", nil, ""},
		{"off without a pull request", map[string]string{"PULL_REQUEST": "false"}, ""},
		{"a workflow", map[string]string{"REFACTOR_WORKFLOW": "arkwarden-refactor.yml"}, ""},
		{"a yaml workflow", map[string]string{"REFACTOR_WORKFLOW": "refactor_1.yaml"}, ""},
		{"with the stage", map[string]string{"REFACTOR_WORKFLOW": "arkwarden-refactor.yml", "REFACTOR_STAGE": "tidy"}, ""},
		{"with drift only", map[string]string{"REFACTOR_WORKFLOW": "arkwarden-refactor.yml", "IMPORT": "false", "DRIFT": "accept", "DRIFT_ACCEPT": "all"}, ""},
		{"without a pull request", map[string]string{"REFACTOR_WORKFLOW": "arkwarden-refactor.yml", "PULL_REQUEST": "false"}, "set pull-request to true"},
		{"with a commit", map[string]string{"REFACTOR_WORKFLOW": "arkwarden-refactor.yml", "PULL_REQUEST": "false", "COMMIT": "true"}, "set pull-request to true"},
		{"with discover", map[string]string{"REFACTOR_WORKFLOW": "arkwarden-refactor.yml", "IMPORT": "false", "DISCOVER": "true"}, "discover opens as a pull request"},
		{"a path", map[string]string{"REFACTOR_WORKFLOW": ".github/workflows/arkwarden-refactor.yml"}, "refactor-workflow must be the file name"},
		{"a parent path", map[string]string{"REFACTOR_WORKFLOW": "../refactor.yml"}, "refactor-workflow must be the file name"},
		{"a name without an extension", map[string]string{"REFACTOR_WORKFLOW": "arkwarden-refactor"}, "refactor-workflow must be the file name"},
		{"another extension", map[string]string{"REFACTOR_WORKFLOW": "refactor.json"}, "refactor-workflow must be the file name"},
		{"a space", map[string]string{"REFACTOR_WORKFLOW": "a b.yml"}, "refactor-workflow must be the file name"},
		{"a command substitution", map[string]string{"REFACTOR_WORKFLOW": "$(id).yml"}, "refactor-workflow must be the file name"},
		{"a semicolon", map[string]string{"REFACTOR_WORKFLOW": "a;rm.yml"}, "refactor-workflow must be the file name"},
		{"a flag", map[string]string{"REFACTOR_WORKFLOW": "-x.yml"}, "refactor-workflow must be the file name"},
		{"a newline", map[string]string{"REFACTOR_WORKFLOW": "a.yml\nb=c"}, "refactor-workflow must be the file name"},
		{"an unknown stage", map[string]string{"REFACTOR_WORKFLOW": "arkwarden-refactor.yml", "REFACTOR_STAGE": "fix"}, "refactor-stage must be one of: tidy"},
		{"an unknown stage without a workflow", map[string]string{"REFACTOR_STAGE": "fix"}, "refactor-stage must be one of: tidy"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out, err := checkInputsWith(t, tt.env)
			if tt.want == "" {
				if err != nil {
					t.Errorf("failed: %v\n%s", err, out)
				}
				return
			}
			if err == nil || !strings.Contains(out, "::error::") || !strings.Contains(out, tt.want) {
				t.Errorf("want a failure mentioning %q: %v\n%s", tt.want, err, out)
			}
		})
	}
}

// dispatchRefactor runs the Hand off to ArkWarden Refactor step's script with
// a gh that records its arguments, one a line, in a file, and exits with
// code. It returns the arguments, the step's outputs and its outcome.
func dispatchRefactor(t *testing.T, env map[string]string, code int) (args []string, outputs map[string]string, out string, err error) {
	t.Helper()
	script, stepEnv := stepOf(t, "Hand off to ArkWarden Refactor")
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(dir, "gh-args")
	// "gh api" answers the default branch; anything else is the dispatch.
	gh := "#!/usr/bin/env bash\n" +
		"if [[ \"$1\" == api ]]; then echo trunk; exit 0; fi\n" +
		"printf '%s\\n' \"$@\" > \"$GH_RECORD\"\n" +
		"echo 'gh said ::set-output name=x::y' >&2\n" +
		"exit " + string(rune('0'+code)) + "\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(gh), 0o755); err != nil {
		t.Fatal(err)
	}
	actionPath, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	githubOutput := filepath.Join(dir, "github-output")
	cmdEnv := []string{
		"PATH=" + bin + ":" + os.Getenv("PATH"), "HOME=" + dir, "GITHUB_ACTION_PATH=" + actionPath,
		"GITHUB_OUTPUT=" + githubOutput, "RUNNER_TEMP=" + dir, "GITHUB_REPOSITORY=acme/infra",
		"GH_RECORD=" + record, "GH_TOKEN=tok",
	}
	vars := map[string]string{
		"REFACTOR_WORKFLOW": "arkwarden-refactor.yml", "REFACTOR_STAGE": "tidy", "PR_BRANCH": "arkwarden-import/import",
		"PR_NUMBER": "42", "DEFAULT_BRANCH": "main",
	}
	for k, v := range env {
		vars[k] = v
	}
	for k, v := range vars {
		if _, ok := stepEnv[k]; !ok {
			t.Fatalf("the step has no variable %s", k)
		}
		cmdEnv = append(cmdEnv, k+"="+v)
	}
	cmd := exec.CommandContext(t.Context(), "bash", "-eo", "pipefail", "-c", script)
	cmd.Dir = dir
	cmd.Env = cmdEnv
	var buf bytes.Buffer
	cmd.Stdout, cmd.Stderr = &buf, &buf
	err = cmd.Run()
	if data, rerr := os.ReadFile(record); rerr == nil {
		args = strings.Split(strings.TrimSpace(string(data)), "\n")
	}
	if _, serr := os.Stat(githubOutput); serr == nil {
		outputs = outputsOf(t, githubOutput)
	}
	return args, outputs, buf.String(), err
}

func TestRefactorHandoffDispatchesTheWorkflow(t *testing.T) {
	args, outputs, out, err := dispatchRefactor(t, nil, 0)
	if err != nil {
		t.Fatalf("failed: %v\n%s", err, out)
	}
	want := []string{
		"workflow", "run", "arkwarden-refactor.yml", "--repo", "acme/infra", "--ref", "main",
		"-f", "arkwarden_import_branch=arkwarden-import/import", "-f", "arkwarden_import_pr=42", "-f", "arkwarden_stage=tidy",
	}
	if strings.Join(args, "\n") != strings.Join(want, "\n") {
		t.Errorf("gh got %q, want %q", args, want)
	}
	if outputs["dispatched"] != "true" {
		t.Errorf("dispatched = %q, want true", outputs["dispatched"])
	}
}

// Without the repository's payload, as a scheduled run has, the default branch
// is looked up.
func TestRefactorHandoffLooksUpTheDefaultBranch(t *testing.T) {
	args, outputs, out, err := dispatchRefactor(t, map[string]string{"DEFAULT_BRANCH": ""}, 0)
	if err != nil {
		t.Fatalf("failed: %v\n%s", err, out)
	}
	if len(args) < 7 || args[5] != "--ref" || args[6] != "trunk" || outputs["dispatched"] != "true" {
		t.Errorf("gh got %q, outputs %v; want --ref trunk", args, outputs)
	}
}

// A dispatch that fails is a warning: the import and its pull request stand.
func TestRefactorHandoffFailureOnlyWarns(t *testing.T) {
	_, outputs, out, err := dispatchRefactor(t, nil, 1)
	if err != nil {
		t.Fatalf("the step failed although only the hand-off did: %v\n%s", err, out)
	}
	if outputs["dispatched"] != "false" {
		t.Errorf("dispatched = %q, want false", outputs["dispatched"])
	}
	if !strings.Contains(out, "::warning::refactor: couldn't dispatch arkwarden-refactor.yml") || !strings.Contains(out, "actions: write") {
		t.Errorf("want a warning that names the permission:\n%s", out)
	}
	// What gh printed is no workflow command.
	if !strings.Contains(out, "::stop-commands::") {
		t.Errorf("gh's output isn't printed between stop-commands and its resume:\n%s", out)
	}
}

// Whatever reaches the step is checked again, and nothing is dispatched.
func TestRefactorHandoffRefusesWhatIsNotValid(t *testing.T) {
	for name, env := range map[string]map[string]string{
		"a path":          {"REFACTOR_WORKFLOW": "../x.yml"},
		"a metacharacter": {"REFACTOR_WORKFLOW": "x.yml;id"},
		"a stage":         {"REFACTOR_STAGE": "fix"},
		"no number":       {"PR_NUMBER": ""},
		"a bad number":    {"PR_NUMBER": "4 2"},
		"a bad branch":    {"PR_BRANCH": "a b"},
		"a flag branch":   {"PR_BRANCH": "--ref"},
	} {
		t.Run(name, func(t *testing.T) {
			args, outputs, out, err := dispatchRefactor(t, env, 0)
			if err != nil {
				t.Fatalf("the step failed: %v\n%s", err, out)
			}
			if args != nil || outputs["dispatched"] != "false" || !strings.Contains(out, "::warning::refactor hand-off skipped") {
				t.Errorf("dispatched %q, outputs %v, want a skip with a warning:\n%s", args, outputs, out)
			}
		})
	}
}

// The step runs only for a pull request this run opened or updated, with the
// hand-off asked for, and the action's output says whether it did.
func TestRefactorHandoffStepCondition(t *testing.T) {
	data, err := os.ReadFile("../action.yml")
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	_, rest, ok := strings.Cut(text, "- name: Hand off to ArkWarden Refactor\n")
	if !ok {
		t.Fatal("action.yml has no Hand off to ArkWarden Refactor step")
	}
	step, _, _ := strings.Cut(rest, "\n    - name:")
	for _, want := range []string{
		"inputs.refactor-workflow != ''", "inputs.pull-request == 'true'",
		"steps.pull-request.outputs.pull-request-operation == 'created'", "steps.pull-request.outputs.pull-request-operation == 'updated'",
	} {
		if !strings.Contains(step, want) {
			t.Errorf("the step's condition lacks %s:\n%s", want, step)
		}
	}
	if !strings.Contains(text, "value: ${{ steps.refactor.outputs.dispatched || 'false' }}") {
		t.Error("the refactor-dispatched output isn't false when the step didn't run")
	}
}
