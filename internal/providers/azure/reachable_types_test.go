// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package azure

import (
	"slices"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
)

func TestReachableTypes(t *testing.T) {
	got, err := ReachableTypes(catalogue.MustBuiltin("azurerm"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.IsSorted(got) {
		t.Error("ReachableTypes() isn't sorted")
	}
	for _, want := range []string{"azurerm_virtual_network", "azurerm_key_vault", microsoftTableType} {
		if !slices.Contains(got, want) {
			t.Errorf("ReachableTypes() lacks %s", want)
		}
	}
	for _, typ := range missingTypes {
		if slices.Contains(got, typ) {
			t.Errorf("ReachableTypes() has %s, which the provider leaves out", typ)
		}
	}
	if len(got) < 200 {
		t.Errorf("ReachableTypes() has %d types, want at least 200", len(got))
	}
}
