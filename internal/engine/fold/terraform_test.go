// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build integration

package fold

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// terraform runs the terraform on PATH in dir.
func terraform(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "terraform", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "TF_IN_AUTOMATION=1", "TF_INPUT=0", "TF_CLI_CONFIG_FILE=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("terraform %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out)
}

// A root applied, then folded, plans as moves and no-ops: no resource is
// created, changed or destroyed, and what refers to the resources still
// reads them. terraform_data is built into Terraform, which needs no
// provider or cloud.
func TestFoldedRootPlansOnlyMoves(t *testing.T) {
	if _, err := exec.LookPath("terraform"); err != nil {
		t.Skip("no terraform on PATH")
	}
	dir := t.TempDir()
	const config = `resource "terraform_data" "web" {
  input = "web"
  triggers_replace = [1, "x"]
}

resource "terraform_data" "api" {
  input = "api"
  triggers_replace = [2, "x"]
}

resource "terraform_data" "jobs" {
  input = "jobs"
  triggers_replace = [3, "x"]
}

output "api" {
  value = terraform_data.api.input
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	terraform(t, dir, "init")
	terraform(t, dir, "apply", "-auto-approve")

	r, err := Files(readDir(t, dir), Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Groups) != 1 {
		t.Fatalf("folded %v, notes %v", r.Groups, r.Notes)
	}
	if err := r.Write(dir); err != nil {
		t.Fatal(err)
	}
	terraform(t, dir, "validate")
	terraform(t, dir, "plan", "-out=folded.plan")
	var plan struct {
		ResourceChanges []struct {
			Address         string `json:"address"`
			PreviousAddress string `json:"previous_address"`
			Change          struct {
				Actions []string `json:"actions"`
			} `json:"change"`
		} `json:"resource_changes"`
	}
	if err := json.Unmarshal([]byte(terraform(t, dir, "show", "-json", "folded.plan")), &plan); err != nil {
		t.Fatal(err)
	}
	if len(plan.ResourceChanges) != 3 {
		t.Fatalf("plan changes %d resources: %+v", len(plan.ResourceChanges), plan.ResourceChanges)
	}
	for _, rc := range plan.ResourceChanges {
		if len(rc.Change.Actions) != 1 || rc.Change.Actions[0] != "no-op" || rc.PreviousAddress == "" {
			t.Errorf("%s is %v, moved from %q", rc.Address, rc.Change.Actions, rc.PreviousAddress)
		}
	}
	// Applying it moves state, and then there is nothing to do.
	terraform(t, dir, "apply", "folded.plan")
	if out := terraform(t, dir, "plan", "-detailed-exitcode"); !strings.Contains(out, "No changes") {
		t.Errorf("after the move:\n%s", out)
	}
}
