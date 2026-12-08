// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package nomenclature

import (
	"regexp"
	"strings"
	"testing"
)

func TestInvalid(t *testing.T) {
	for _, tc := range []struct {
		name         string
		resourceType string
		cloudName    string
		judged       bool
		want         []string // substrings of the reasons, in order
	}{
		{"azure valid", "azurerm_storage_account", "stappprod001", true, nil},
		{"azure characters", "azurerm_storage_account", "st-app-prod", true, []string{"character rule"}},
		{"azure too short", "azurerm_storage_account", "ab", true, []string{"2 characters; the minimum is 3"}},
		{"azure too long and no pattern run", "azurerm_storage_account", strings.Repeat("a", 25), true, []string{"25 characters; the maximum is 24"}},
		{"azure length only", "azurerm_resource_group", "rg-app-prod-uks-001", true, nil},
		{"azure length only, too long", "azurerm_resource_group", strings.Repeat("g", 91), true, []string{"maximum is 90"}},
		{"google valid", "google_compute_network", "vpc-shared-prod", true, nil},
		{"google characters", "google_compute_network", "VPC_shared", true, []string{"character rule"}},
		{"google other name attribute", "google_project", "prj-c-logging-a1b2", true, nil},
		{"google project too short", "google_project", "prj", true, []string{"minimum is 6", "character rule"}},
		{"aws valid", "aws_s3_bucket", "my-logs", true, nil},
		{"aws legacy bucket", "aws_s3_bucket", "My_Legacy_Bucket", true, []string{"character rule"}},
		{"aws reserved prefix", "aws_s3_bucket", "xn--logs", true, []string{`starts with "xn--"`}},
		{"aws reserved suffix", "aws_s3_bucket", "logs-s3alias", true, []string{`ends with "-s3alias"`}},
		{"aws case-insensitive prefix", "aws_security_group", "SG-web", true, []string{`starts with "sg-"`}},
		{"aws no maximum under the type bound", "aws_sqs_queue", "queue.fifo", true, nil},
		{"aws name tag type has no rule", "aws_vpc", "anything at all", false, nil},
		{"unknown type of a known cloud", "azurerm_no_such_thing", "x", false, nil},
		{"azure rule in words only", "azurerm_active_directory_domain_service", "x", false, nil},
		{"other provider", "azapi_resource", "x", false, nil},
		{"a name too long for the pattern to run on", "aws_lambda_function", strings.Repeat("a", 5000), true, []string{"maximum is 64"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			judged, reasons := Invalid(tc.resourceType, tc.cloudName)
			if judged != tc.judged {
				// A rule set the vendor files change may judge more: say which type to look at.
				t.Fatalf("Invalid(%q): judged %v, want %v", tc.resourceType, judged, tc.judged)
			}
			if len(reasons) != len(tc.want) {
				t.Fatalf("Invalid(%q, %q): reasons %q, want %d containing %q", tc.resourceType, tc.cloudName, reasons, len(tc.want), tc.want)
			}
			for i, want := range tc.want {
				if !strings.Contains(reasons[i], want) {
					t.Errorf("reason %d: %q lacks %q", i, reasons[i], want)
				}
			}
		})
	}
}

// A name past what any pattern should read is judged by its length alone,
// and one that breaks no length rule is not judged at all.
func TestInvalidBoundsThePatternInput(t *testing.T) {
	judged, reasons := Invalid("aws_security_group", strings.Repeat("a", MaxPatternInput+1))
	if !judged || len(reasons) != 1 || !strings.Contains(reasons[0], "maximum is 255") {
		t.Errorf("a name over the maximum: judged %v, reasons %q", judged, reasons)
	}
	// aws_s3_bucket's maximum is 63, so use a type whose rules have a pattern and no maximum.
	for _, resourceType := range []string{"azurerm_key_vault", "google_compute_network"} {
		judged, reasons := Invalid(resourceType, strings.Repeat("a", MaxPatternInput+1))
		if !judged || len(reasons) != 1 || !strings.Contains(reasons[0], "maximum") {
			t.Errorf("%s: judged %v, reasons %q", resourceType, judged, reasons)
		}
	}
}

// Every pattern the vendored data holds is RE2 and runs in time that grows
// with the name's length alone: compile all, and run each against long
// names built to make a backtracking engine slow.
func TestEveryPatternCompilesAndRunsBounded(t *testing.T) {
	long := strings.Repeat("a", MaxPatternInput) + "!"
	for _, name := range []string{"azure", "google", "aws"} {
		c := clouds[name]
		c.load(name)
		for resourceType, e := range c.entries {
			if e.rules == nil || e.rules.Pattern == nil {
				continue
			}
			re, err := regexp.Compile(*e.rules.Pattern)
			if err != nil {
				t.Errorf("%s: %v", resourceType, err)
				continue
			}
			re.MatchString(long)
			if e.rules.compiled() == nil {
				t.Errorf("%s: its pattern doesn't compile in the loader", resourceType)
			}
		}
	}
}

func TestNamedFrom(t *testing.T) {
	for _, tc := range []struct {
		name         string
		resourceType string
		after        map[string]any
		want         Named
		ok           bool
	}{
		{"name argument", "azurerm_key_vault", map[string]any{"name": "kv-app-prod", "location": "UK South"}, Named{Name: "kv-app-prod", Abbreviation: "kv", Location: "UK South"}, true},
		{"other argument", "aws_s3_bucket", map[string]any{"bucket": "logs", "region": "eu-west-2"}, Named{Name: "logs", Location: "eu-west-2"}, true},
		{"google location", "google_compute_network", map[string]any{"name": "vpc-a"}, Named{Name: "vpc-a", Abbreviation: "vpc"}, true},
		{"name tag", "aws_instance", map[string]any{"tags": map[string]any{"Name": "web-1", "env": "prod"}}, Named{Name: "web-1"}, true},
		{"no name tag", "aws_instance", map[string]any{"tags": map[string]any{"env": "prod"}}, Named{}, false},
		{"tags not a map", "aws_instance", map[string]any{"tags": "x"}, Named{}, false},
		{"abbreviation variant", "azurerm_cognitive_account", map[string]any{"name": "oai-x", "kind": "OpenAI"}, Named{Name: "oai-x", Abbreviation: "oai"}, true},
		{"no variant holds", "azurerm_cognitive_account", map[string]any{"name": "x", "kind": "Other"}, Named{Name: "x"}, true},
		{"name not a string", "azurerm_key_vault", map[string]any{"name": 3.0}, Named{}, false},
		{"name unknown", "azurerm_key_vault", map[string]any{"name": nil}, Named{}, false},
		{"empty name", "azurerm_key_vault", map[string]any{"name": ""}, Named{}, false},
		{"unknown type", "azurerm_no_such_thing", map[string]any{"name": "x"}, Named{}, false},
		{"other provider", "kubernetes_namespace", map[string]any{"name": "x"}, Named{}, false},
		{"too long to judge", "azurerm_key_vault", map[string]any{"name": strings.Repeat("a", MaxPatternInput+1)}, Named{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := NamedFrom(tc.resourceType, tc.after)
			if ok != tc.ok || got != tc.want {
				t.Errorf("NamedFrom(%q): got %+v, %v; want %+v, %v", tc.resourceType, got, ok, tc.want, tc.ok)
			}
		})
	}
}

func TestVariantsReadNestedBlocks(t *testing.T) {
	entry := &entry{variants: []variant{{when: condition{Path: "capabilities.name", Equals: ptr("EnableMongo")}, abbreviation: "cosmon"}}, abbreviation: "cosno"}
	nested := map[string]any{"capabilities": []any{map[string]any{"name": "EnableServerless"}, map[string]any{"name": "EnableMongo"}}}
	if got := entry.abbreviationFor(nested); got != "cosmon" {
		t.Errorf("a variant holds when any value on its path matches: got %q", got)
	}
	if got := entry.abbreviationFor(map[string]any{}); got != "cosno" {
		t.Errorf("without the argument: got %q", got)
	}
}

func ptr(s string) *string { return &s }
