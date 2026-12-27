// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package engine

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// A provider that rejects the value of a sensitive variable may quote it:
// no check or error of verify holds it.
func TestVerifyHidesTheValuesOfSensitiveVariables(t *testing.T) {
	const fromEnv, fromFile = "Env-invented-pw1", "File-invented-pw2"
	t.Setenv("TF_VAR_env_password", fromEnv)
	dir := t.TempDir()
	for name, content := range map[string]string{
		"main.tf": `variable "env_password" {
  type      = string
  sensitive = true
}
variable "file_password" {
  type      = string
  sensitive = true
}
`,
		"secrets.auto.tfvars": `file_password = "` + fromFile + "\"\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	newTF := func(d string) (tfrun.Terraform, error) {
		return &fakeTerraform{dir: d, plans: []fakePlan{{diags: []tfjson.Diagnostic{{Severity: tfjson.DiagnosticSeverityError, Summary: "Invalid value", Detail: "got " + fromEnv + " and \"" + fromFile + "\""}}}}}, nil
	}
	checks, err := Verify(context.Background(), newTF, dir, Options{})
	out, merr := json.Marshal(checks)
	if merr != nil {
		t.Fatal(merr)
	}
	text := string(out)
	if err != nil {
		text += err.Error()
	}
	if !strings.Contains(text, "Invalid value") {
		t.Fatalf("no diagnostic: %s", text)
	}
	for _, v := range []string{fromEnv, fromFile} {
		if strings.Contains(text, v) {
			t.Errorf("holds %q: %s", v, text)
		}
	}
}
