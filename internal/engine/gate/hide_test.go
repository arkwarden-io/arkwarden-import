// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package gate

import (
	"encoding/json"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"

	"github.com/arkwarden-io/arkwarden-import/internal/engine/secret"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/tfrun"
)

// A diagnostic's detail is written on one line, so a value of several
// lines, such as a key, is looked for that way too.
func TestHideValuesFindsAValueOfSeveralLines(t *testing.T) {
	t.Parallel()
	const key = "-----BEGIN INVENTED KEY-----\nInventedLineOne0123\n  InventedLineTwo4567\n-----END INVENTED KEY-----\n"
	checks := Gate{{Details: []string{tfrun.DiagnosticMessage(tfjson.Diagnostic{Summary: "Invalid key", Detail: "got " + key})}}}
	HideValues(checks, secret.TextForms([]string{key}))
	if got := checks[0].Details[0]; strings.Contains(got, "InventedLine") {
		t.Errorf("shown %q", got)
	}
}

func TestHideValuesCleansFindingsAndChanges(t *testing.T) {
	t.Parallel()
	const v = "Invented-value-42"
	checks := Gate{{
		Findings: []Finding{{Rule: v, Severity: v, Location: v, Message: "got " + v, Resource: "a." + v, Scanner: v}},
		Changes:  []PlannedChange{{Address: `aws_x.y["` + v + `"]`, Actions: []string{v}, Attributes: []string{"tags." + v}}},
	}}
	HideValues(checks, secret.TextForms([]string{v}))
	// The exported fields are all a report can show.
	out, err := json.Marshal(checks)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), v) {
		t.Errorf("shown %s", out)
	}
}
