// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package nomenclature

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func parsePolicy(t *testing.T, doc string) *Policy {
	t.Helper()
	p := &Policy{}
	decoder := yaml.NewDecoder(strings.NewReader(doc))
	decoder.KnownFields(true)
	if err := decoder.Decode(p); err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestPolicyValidate(t *testing.T) {
	for _, tc := range []struct {
		name, doc, want string
	}{
		{"empty", "{}", ""},
		{"one preset", "preset: azure-caf", ""},
		{"presets", "preset: [azure-caf, google-blueprint]", ""},
		{"unknown preset", "preset: nope", `unknown preset "nope"`},
		{"unknown placeholder", `pattern: "{abbr}-{team}"`, "unknown placeholder {team}"},
		{"no placeholder", `pattern: "fixed"`, "no placeholder"},
		{"env not a word", "env: [\"a b\"]", "env"},
		{"region code not a word", "regions: {uksouth: \"u-k\"}", "regions.uksouth"},
		{"a pattern with every placeholder", `pattern: "{abbr}-{workload}-{env}-{region}-{instance}"`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &Policy{}
			if err := yaml.Unmarshal([]byte(tc.doc), p); err != nil {
				t.Fatal(err)
			}
			err := p.Validate()
			switch {
			case tc.want == "" && err != nil:
				t.Errorf("unexpected error: %v", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("error %v, want one containing %q", err, tc.want)
			}
		})
	}
}

func TestPolicyOffConvention(t *testing.T) {
	const full = `
pattern: "{abbr}-{workload}-{env}-{region}-{instance}"
env: [dev, prod]
regions: { uksouth: uks, westeurope: weu }
`
	for _, tc := range []struct {
		name         string
		policy       string
		resourceType string
		named        Named
		judged       bool
		off          bool
	}{
		{"pattern holds", full, "azurerm_key_vault", Named{Name: "kv-app-prod-uks-001", Abbreviation: "kv", Location: "UK South"}, true, false},
		{"pattern holds ignoring case", full, "azurerm_key_vault", Named{Name: "KV-App-PROD-UKS-001", Abbreviation: "kv", Location: "uksouth"}, true, false},
		{"wrong region code for the location", full, "azurerm_key_vault", Named{Name: "kv-app-prod-weu-001", Abbreviation: "kv", Location: "uksouth"}, true, true},
		{"any listed region code without a location", full, "azurerm_key_vault", Named{Name: "kv-app-prod-weu-001", Abbreviation: "kv"}, true, false},
		{"unlisted env", full, "azurerm_key_vault", Named{Name: "kv-app-test-uks-001", Abbreviation: "kv", Location: "uksouth"}, true, true},
		{"no abbreviation", full, "azurerm_key_vault", Named{Name: "app-prod-uks-001", Location: "uksouth"}, false, false},
		{"abbreviation missing from the name", full, "azurerm_key_vault", Named{Name: "app-prod-uks-001", Abbreviation: "kv", Location: "uksouth"}, true, true},
		{"separators optional when the name has none", full, "azurerm_storage_account", Named{Name: "stappproduks001", Abbreviation: "st", Location: "uksouth"}, true, false},
		{"separators optional only when it has none", full, "azurerm_storage_account", Named{Name: "st-appproduks001", Abbreviation: "st", Location: "uksouth"}, true, true},
		{"abbr pattern skips aws", full, "aws_s3_bucket", Named{Name: "logs"}, false, false},
		{"abbr pattern skips aws name tag", full, "aws_instance", Named{Name: "web"}, false, false},
		{"pattern without abbr applies to aws", `pattern: "{workload}-{env}"`, "aws_s3_bucket", Named{Name: "logs-prod"}, true, false},
		{"pattern without abbr flags aws", `pattern: "{workload}-{env}"`, "aws_s3_bucket", Named{Name: "logs_prod"}, true, true},
		{"name tag judged by a pattern", `pattern: "{workload}-{env}"`, "aws_instance", Named{Name: "web-prod"}, true, false},
		{"name tag off the pattern", `pattern: "{workload}-{env}"`, "aws_instance", Named{Name: "web_prod"}, true, true},
		{"preset does not apply to a name tag", "preset: azure-caf", "aws_instance", Named{Name: "web"}, false, false},
		{"azure preset holds", "preset: azure-caf", "azurerm_key_vault", Named{Name: "app-kv-prod", Abbreviation: "kv"}, true, false},
		{"azure preset, joined", "preset: azure-caf", "azurerm_storage_account", Named{Name: "stappprod", Abbreviation: "st"}, true, false},
		{"azure preset, abbreviation only inside a word", "preset: azure-caf", "azurerm_key_vault", Named{Name: "akv-app", Abbreviation: "kv"}, true, true},
		{"azure preset does not judge google", "preset: azure-caf", "google_compute_network", Named{Name: "net", Abbreviation: "vpc"}, false, false},
		{"google preset", "preset: google-blueprint", "google_compute_network", Named{Name: "vpc-shared-prod", Abbreviation: "vpc"}, true, false},
		{"google preset, off", "preset: google-blueprint", "google_compute_network", Named{Name: "shared", Abbreviation: "vpc"}, true, true},
		{"preset without an abbreviation", "preset: google-blueprint", "google_compute_network", Named{Name: "shared"}, false, false},
		{"no convention", "{}", "azurerm_key_vault", Named{Name: "x", Abbreviation: "kv"}, false, false},
		{"pattern wins over preset", `{pattern: "{workload}", preset: azure-caf}`, "azurerm_key_vault", Named{Name: "app", Abbreviation: "kv"}, true, false},
		{"long names are not judged", full, "azurerm_key_vault", Named{Name: strings.Repeat("a", maxConventionName+1), Abbreviation: "kv"}, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := parsePolicy(t, tc.policy)
			judged, problem := p.OffConvention(tc.resourceType, tc.named)
			if judged != tc.judged || (problem != "") != tc.off {
				t.Errorf("judged %v, problem %q; want judged %v, off %v", judged, problem, tc.judged, tc.off)
			}
		})
	}
	var none *Policy
	if judged, problem := none.OffConvention("azurerm_key_vault", Named{Name: "x", Abbreviation: "kv"}); judged || problem != "" {
		t.Errorf("a nil policy judges nothing: %v %q", judged, problem)
	}
}

// A pattern cannot make the match slow: its slots are bounded.
func TestPolicyOffConventionIsBounded(t *testing.T) {
	p := parsePolicy(t, `pattern: "{workload}-{workload}-{workload}-{workload}-{workload}-{env}"`)
	name := strings.Repeat("a-", 60) + "!"
	if judged, problem := p.OffConvention("aws_s3_bucket", Named{Name: name}); !judged || problem == "" {
		t.Errorf("got %v %q", judged, problem)
	}
}

func TestPolicyExempts(t *testing.T) {
	p := parsePolicy(t, `exempt: ["azurerm_resource_group.legacy_*", "aws_s3_bucket.logs", "module.net.azurerm_storage_account.sa"]`)
	for address, want := range map[string]bool{
		"azurerm_resource_group.legacy_a":                        true,
		"azurerm_resource_group.current":                         false,
		"aws_s3_bucket.logs":                                     true,
		"aws_s3_bucket.logs2":                                    false,
		"aws_s3_bucket.logs[0]":                                  true,
		`aws_s3_bucket.logs["a"]`:                                true,
		"module.app.aws_s3_bucket.logs":                          true,
		`module.net["a"].azurerm_storage_account.sa[0]`:          true,
		"module.other.azurerm_storage_account.sa":                false,
		"module.app.azurerm_resource_group.legacy_b":             true,
		"module.app.module.deep.azurerm_resource_group.leg":      false,
		"module.app.module.deep.azurerm_resource_group.legacy_c": true,
	} {
		if got := p.Exempts(address); got != want {
			t.Errorf("Exempts(%q): got %v, want %v", address, got, want)
		}
	}
	var none *Policy
	if none.Exempts("x.y") {
		t.Error("a nil policy exempts nothing")
	}
}
