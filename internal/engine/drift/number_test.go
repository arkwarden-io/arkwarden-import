// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package drift

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	tfjson "github.com/hashicorp/terraform-json"
)

// A state read with its numbers as they are written has json.Number, whose
// secrets are hidden like any other.
func TestDriftHidesNumericSecrets(t *testing.T) {
	t.Parallel()
	var state tfjson.State
	state.UseJSONNumber(true)
	if err := json.Unmarshal([]byte(`{"format_version":"1.0","values":{"root_module":{"resources":[{"address":"aws_x.y","mode":"managed","type":"aws_x","name":"y","values":{"settings":{"db_password":84629137}},"sensitive_values":{}}]}}}`), &state); err != nil {
		t.Fatal(err)
	}
	values := state.Values.RootModule.Resources[0].AttributeValues["settings"]
	if _, ok := values.(map[string]any)["db_password"].(json.Number); !ok {
		t.Fatalf("not a json.Number: %T", values.(map[string]any)["db_password"])
	}
	if forms := driftSecretForms(&state); !slices.Contains(forms, "84629137") {
		t.Errorf("forms %q", forms)
	}
	if got := fmt.Sprint(redactNamed(values, "settings", true, nil)); strings.Contains(got, "84629137") {
		t.Errorf("shown %s", got)
	}
}
