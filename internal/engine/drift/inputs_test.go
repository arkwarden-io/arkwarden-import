// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package drift

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// A plan's error can quote the value of a sensitive variable, which the
// state may not hold.
func TestDriftPlanErrorsHideVariableValues(t *testing.T) {
	const value = "Env-invented-pw1"
	t.Setenv("TF_VAR_env_password", value)
	dir, staging := driftRoot(t, map[string]string{"extra.tf": "variable \"env_password\" {\n  sensitive = true\n}\n"})
	diag, err := json.Marshal(map[string]any{"type": "diagnostic", "diagnostic": map[string]any{"severity": "error", "summary": "Invalid value", "detail": "got " + value}})
	if err != nil {
		t.Fatal(err)
	}
	var calls []string
	root := &fakeDriftTerraform{name: "root", calls: &calls, state: driftState}
	copied := &fakeDriftTerraform{name: "staged", calls: &calls, planOutput: string(diag) + "\n"}
	_, err = Check(context.Background(), root, dir, staging, func(string) (tfrun.DriftTerraform, error) { return copied, nil }, Options{})
	if err == nil || strings.Contains(err.Error(), value) || !strings.Contains(err.Error(), "Invalid value") {
		t.Errorf("error %v", err)
	}
}
