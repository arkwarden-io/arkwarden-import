// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package nomenclature

import (
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"testing"
)

func TestAbbreviations(t *testing.T) {
	for _, tc := range []struct {
		resourceType string
		want         []string
	}{
		{"azurerm_key_vault", []string{"kv"}},
		{"azurerm_resource_group", []string{"rg"}},
		{"google_compute_firewall_policy", []string{"fw"}},
		{"azurerm_cosmosdb_account", []string{"cosno", "cosmon", "coscas", "cosgrm", "costab"}},
		{"aws_s3_bucket", nil},
		{"azapi_resource", nil},
		{"azurerm_no_such_thing", nil},
	} {
		if got := Abbreviations(tc.resourceType); !slices.Equal(got, tc.want) {
			t.Errorf("Abbreviations(%q): got %v, want %v", tc.resourceType, got, tc.want)
		}
	}
}

func TestWithoutAbbreviation(t *testing.T) {
	for _, tc := range []struct {
		resourceType, label, want string
	}{
		{"azurerm_key_vault", "kv_app_prod", "app_prod"},
		{"azurerm_key_vault", "app_prod_kv", "app_prod"},
		{"azurerm_key_vault", "app_kv_prod", "app_prod"},
		{"azurerm_key_vault", "akv_app", "akv_app"},
		{"azurerm_key_vault", "kv", "kv"},
		{"azurerm_key_vault", "app_prod", "app_prod"},
		{"azurerm_resource_group", "rg_app_prod_uks_001", "app_prod_uks_001"},
		{"azurerm_cosmosdb_account", "oai_x", "oai_x"},
		{"azurerm_cosmosdb_account", "cosmon_shop", "shop"},
		{"aws_s3_bucket", "s3_logs", "s3_logs"},
		{"azapi_resource", "kv_app", "kv_app"},
	} {
		if got := strings.Join(WithoutAbbreviation(tc.resourceType, strings.Split(tc.label, "_")), "_"); got != tc.want {
			t.Errorf("WithoutAbbreviation(%q, %q): got %q, want %q", tc.resourceType, tc.label, got, tc.want)
		}
	}
}

// The vendored files are the ones SOURCE names: a file edited by hand, or
// a release synced without its SOURCE, fails here.
func TestVendoredFilesMatchSource(t *testing.T) {
	source, err := data.ReadFile("data/SOURCE")
	if err != nil {
		t.Fatal(err)
	}
	sums := map[string]string{}
	for _, line := range strings.Split(string(source), "\n") {
		if key, value, ok := strings.Cut(line, "="); ok && !strings.HasPrefix(line, "#") {
			sums[key] = value
		}
	}
	if sums["version"] == "" || sums["tarball"] == "" {
		t.Fatalf("SOURCE names no release or tarball: %q", source)
	}
	for _, name := range []string{"azure", "google", "aws"} {
		content, err := data.ReadFile("data/" + name + "/rules.json")
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(content)
		if got := hex.EncodeToString(sum[:]); got != sums[name] {
			t.Errorf("%s/rules.json has sha256 %s, SOURCE says %s: run make nomenclature VERSION=%s", name, got, sums[name], sums["version"])
		}
	}
}
