// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package secret

import (
	"strings"
	"testing"
)

// A short or common secret is taken out by its place: the same word
// elsewhere stays.
func TestShortSecretsAreMovedByPlace(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeGenerated(t, dir, `resource "aws_lambda_function" "api" {
  description = "admin default"
  environment {
    variables = {
      ADMIN_PASSWORD = "admin"
      DB_PASSWORD    = "default"
      DB_USER        = "admin"
    }
  }
}

resource "aws_ecs_task_definition" "app" {
  container_definitions = "[{\"name\":\"default\",\"user\":\"abc12\",\"environment\":[{\"name\":\"DB_PASSWORD\",\"value\":\"abc12\"}]}]"
}

resource "aws_x" "y" {
  document = jsonencode({
    db_password = 84629137
    maxTokens   = 4096
  })
  raw = "{\"db_password\": 84629138, \"port\": 5432}"
}
`)
	vars, _, err := LiteralsToVariables(dir+"/"+generatedFile, nil)
	if err != nil {
		t.Fatal(err)
	}
	out := readGenerated(t, dir)
	for _, want := range []string{`"admin default"`, `DB_USER        = "admin"`, "maxTokens   = 4096"} {
		if !strings.Contains(out, want) {
			t.Errorf("lost %s:\n%s", want, out)
		}
	}
	for _, gone := range []string{`= "default"`, `ADMIN_PASSWORD = "admin"`, `\"value\":\"abc12\"`, "84629137", "84629138"} {
		if strings.Contains(out, gone) {
			t.Errorf("kept %s:\n%s", gone, out)
		}
	}
	// The container definitions repeat abc12 outside its place, so the
	// whole string moves and no other field is rewritten.
	if !strings.Contains(out, "container_definitions = var.") {
		t.Errorf("container definitions not moved whole:\n%s", out)
	}
	for _, v := range vars {
		if v.value == "84629137" && v.Type.FriendlyName() != "number" {
			t.Errorf("%s is a %s, want a number", v.Variable, v.Type.FriendlyName())
		}
	}
	if found := Literals(writeGenerated(t, dir, out)); len(found) > 0 {
		t.Errorf("left: %v", found)
	}
	for _, v := range KnownValues(vars) {
		if v == "admin" || v == "abc12" || v == "default" {
			t.Errorf("%q would be searched for in all text", v)
		}
	}
}

func TestScriptsWithSettingsUnderSecretNames(t *testing.T) {
	t.Parallel()
	for _, script := range []string{"password: |\n  x", "lock_passwd: false\nssh_pwauth: true", "x --password-stdin -u me"} {
		if got := scriptSecret(script); got != "" {
			t.Errorf("scriptSecret(%q) = %q", script, got)
		}
	}
	if _, reason := splitSecret([]string{"--password-stdin", "-u"}, 1); reason != "" {
		t.Errorf("a flag is a value: %q", reason)
	}
	if scriptSecret("export DB_PASSWORD=abc12") == "" {
		t.Error("a short password in a script isn't found")
	}
}
