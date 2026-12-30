// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package action

import (
	"os"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// The input is off by default, and only when on does it give the import or
// the discover --check-public-access.
func TestCheckPublicAccessInput(t *testing.T) {
	t.Parallel()
	content, err := os.ReadFile("../action.yml")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Inputs map[string]struct {
			Default string `yaml:"default"`
		} `yaml:"inputs"`
	}
	if err := yaml.Unmarshal(content, &doc); err != nil {
		t.Fatal(err)
	}
	if got := doc.Inputs["check-public-access"].Default; got != "false" {
		t.Errorf("check-public-access defaults to %q, want false", got)
	}
	const line = `[[ "$CHECK_PUBLIC_ACCESS" == true ]] && args+=(--check-public-access)`
	for _, name := range []string{"Check the import", "Check the discover"} {
		script, env := stepOf(t, name)
		if !strings.Contains(script, line) || env["CHECK_PUBLIC_ACCESS"] != "${{ inputs.check-public-access }}" {
			t.Errorf("%s: env %q, script:\n%s", name, env["CHECK_PUBLIC_ACCESS"], script)
		}
	}
}
