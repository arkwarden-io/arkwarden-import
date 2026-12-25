// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
)

func TestParseSchemas(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := parseSchemas(f)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Schema{
		"registry.terraform.io/hashicorp/aws": {
			Resources:            []string{"aws_iam_role", "aws_instance", "aws_vpc"},
			ListResources:        []string{"aws_iam_role", "aws_subnet", "aws_vpc"},
			ListWithRequiredArgs: []string{"aws_iam_role", "aws_subnet"},
		},
		"registry.terraform.io/hashicorp/google": {
			Resources:     []string{"google_compute_network"},
			ListResources: nil,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseSchemas() = %#v, want %#v", got, want)
	}
}

func TestParseSchemasRejectsBadJSON(t *testing.T) {
	if _, err := parseSchemas(strings.NewReader("{")); err == nil {
		t.Error("parseSchemas() of truncated JSON = nil error")
	}
}

func TestListedTypes(t *testing.T) {
	page := "# Services\n\nThe types `aws_prose` isn't a row.\n\n" +
		"| Service | Terraform types |\n|---|---|\n" +
		"| `api_gateway` | `aws_api_gateway_rest_api`, `aws_api_gateway_stage` |\n" +
		"| `cloud_asset` (opt-in) | whichever types the cloud's inventory returns |\n" +
		"| `vpc` | `aws_vpc` |\n"
	got := listedTypes([]byte(page))
	want := map[string]bool{"aws_api_gateway_rest_api": true, "aws_api_gateway_stage": true, "aws_vpc": true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("listedTypes() = %v, want %v", got, want)
	}
}

func TestReadCaps(t *testing.T) {
	file := filepath.Join(t.TempDir(), "caps.json")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"hashicorp/aws": {"below": "6.74.0", "reason": "r"}, "hashicorp/azurerm": {"below": "5.16.0", "reason": "r"}}`)
	got, err := readCaps(file)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"hashicorp/aws": "6.74.0", "hashicorp/azurerm": "5.16.0"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("readCaps() = %v, want %v", got, want)
	}
	write(`{"hashicorp/aws": {"reason": "r"}}`)
	if _, err := readCaps(file); err == nil {
		t.Error("readCaps() of a cap with no release = nil error")
	}
	write(`{`)
	if _, err := readCaps(file); err == nil {
		t.Error("readCaps() of truncated JSON = nil error")
	}
	if _, err := readCaps(filepath.Join(t.TempDir(), "none.json")); err == nil {
		t.Error("readCaps() of a missing file = nil error")
	}
}

// TestProviderCapsFile reads the importer's own caps file, which the
// nightly run reads too.
func TestProviderCapsFile(t *testing.T) {
	caps, err := readCaps(filepath.Join("..", "..", "..", "importer", "provider_caps.json"))
	if err != nil {
		t.Fatal(err)
	}
	for source := range caps {
		if !slices.Contains(providers, source) {
			t.Errorf("the cap on %s names a provider listcoverage doesn't count", source)
		}
	}
}

func TestRequiredProviders(t *testing.T) {
	got := requiredProviders([]string{"hashicorp/aws", "hashicorp/google"}, map[string]string{"hashicorp/aws": "< 6.74.0"})
	want := "terraform {\n  required_providers {\n" +
		"    aws = { source = \"hashicorp/aws\", version = \"< 6.74.0\" }\n" +
		"    google = { source = \"hashicorp/google\" }\n" +
		"  }\n}\n"
	if got != want {
		t.Errorf("requiredProviders() =\n%s\nwant\n%s", got, want)
	}
}

func TestKnownTypes(t *testing.T) {
	listed := map[string]bool{"azurerm_key_vault": true}
	azurerm, err := knownTypes("hashicorp/azurerm", listed)
	if err != nil {
		t.Fatal(err)
	}
	if azurerm.Reachable == nil || !azurerm.Reachable["azurerm_virtual_network"] {
		t.Errorf("knownTypes(azurerm).Reachable lacks azurerm_virtual_network: %d types", len(azurerm.Reachable))
	}
	if !azurerm.Catalogued["azurerm_key_vault"] || !azurerm.Listed["azurerm_key_vault"] {
		t.Error("knownTypes(azurerm) lacks azurerm_key_vault in the catalogue or among those listed")
	}
	aws, err := knownTypes("hashicorp/aws", listed)
	if err != nil {
		t.Fatal(err)
	}
	if aws.Reachable != nil {
		t.Error("knownTypes(aws).Reachable isn't nil")
	}
	if !aws.Catalogued["aws_vpc"] {
		t.Error("knownTypes(aws).Catalogued lacks aws_vpc")
	}
	// awscc has no catalogue.
	awscc, err := knownTypes("hashicorp/awscc", listed)
	if err != nil {
		t.Fatal(err)
	}
	if len(awscc.Catalogued) != 0 {
		t.Errorf("knownTypes(awscc).Catalogued has %d types, want none", len(awscc.Catalogued))
	}
}

func TestCompare(t *testing.T) {
	schema := Schema{
		Resources:            []string{"aws_iam_role", "aws_instance", "aws_vpc", "aws_s3_bucket"},
		ListResources:        []string{"aws_iam_role", "aws_s3_bucket", "aws_vpc"},
		ListWithRequiredArgs: []string{"aws_iam_role", "aws_s3_bucket"},
	}
	catalogued := map[string]bool{"aws_iam_role": true, "aws_vpc": true}
	tests := []struct {
		name   string
		schema Schema
		known  Known
		want   Coverage
	}{
		{
			name:   "some listed",
			schema: schema,
			known:  Known{Listed: map[string]bool{"aws_vpc": true, "aws_instance": true}, Catalogued: catalogued},
			want: Coverage{
				Provider: "hashicorp/aws", Version: "6.0.0", Resources: 4, ListResources: 3, FirstListRelease: "6.14.0",
				Unlisted: []string{"aws_iam_role", "aws_s3_bucket"}, UnlistedWithRequiredArgs: 2, UnlistedInCatalogue: 1,
			},
		},
		{
			name:   "all listed",
			schema: schema,
			known:  Known{Listed: map[string]bool{"aws_vpc": true, "aws_iam_role": true, "aws_s3_bucket": true}, Catalogued: catalogued},
			want:   Coverage{Provider: "hashicorp/aws", Version: "6.0.0", Resources: 4, ListResources: 3, FirstListRelease: "6.14.0", Unlisted: []string{}},
		},
		{
			name:   "no list resources",
			schema: Schema{Resources: []string{"aws_vpc"}},
			known:  Known{Listed: map[string]bool{}},
			want:   Coverage{Provider: "hashicorp/aws", Version: "6.0.0", Resources: 1, FirstListRelease: "6.14.0", Unlisted: []string{}},
		},
		{
			name:   "reachable by Resource Graph",
			schema: schema,
			known:  Known{Listed: map[string]bool{}, Catalogued: map[string]bool{}, Reachable: map[string]bool{"aws_s3_bucket": true, "aws_other": true}},
			want: Coverage{
				Provider: "hashicorp/aws", Version: "6.0.0", Resources: 4, ListResources: 3, FirstListRelease: "6.14.0",
				Unlisted: []string{"aws_iam_role", "aws_s3_bucket", "aws_vpc"}, UnlistedWithRequiredArgs: 2, UnlistedInResourceGraph: intPtr(1),
			},
		},
		{
			name:   "Resource Graph reaches none",
			schema: Schema{Resources: []string{"aws_vpc"}, ListResources: []string{"aws_vpc"}},
			known:  Known{Listed: map[string]bool{}, Reachable: map[string]bool{}},
			want: Coverage{
				Provider: "hashicorp/aws", Version: "6.0.0", Resources: 1, ListResources: 1, FirstListRelease: "6.14.0",
				Unlisted: []string{"aws_vpc"}, UnlistedInResourceGraph: intPtr(0),
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := compare("hashicorp/aws", "6.0.0", tt.schema, tt.known)
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("compare() = %#v, want %#v", got, tt.want)
			}
		})
	}
	t.Run("no known first release", func(t *testing.T) {
		if got := compare("hashicorp/awscc", "1.0.0", schema, Known{}); got.FirstListRelease != "" {
			t.Errorf("compare(awscc).FirstListRelease = %q, want none", got.FirstListRelease)
		}
	})
}

func intPtr(n int) *int { return &n }

func TestWriteMarkdown(t *testing.T) {
	const header = "## Terraform list resources\n\n" +
		"The resource types `terraform query` can discover in the newest release of each provider and in the release arkwarden-import pins it to (the newest under its cap, where it has one), and those of them no arkwarden-import lister lists. Of the latter, the table counts those that need arguments set, those the built-in catalogue knows and, for azurerm, those Resource Graph reaches (n/a for providers without it).\n\n" +
		"| Provider | Release | Version | Resources | List resources | % | First release with list resources | Not listed by arkwarden-import | of which need arguments | of which in the catalogue | of which in Resource Graph |\n|---|---|---|---:|---:|---:|---|---:|---:|---:|---:|\n"
	tests := []struct {
		name   string
		report []Coverage
		want   string
	}{
		{
			name:   "every list resource listed",
			report: []Coverage{{Provider: "hashicorp/google", Version: "7.1.0", Resources: 3, ListResources: 1, FirstListRelease: "7.0.0", Unlisted: []string{}}},
			want:   header + "| `hashicorp/google` | newest | 7.1.0 | 3 | 1 | 33.3 | 7.0.0 | 0 | 0 | 0 | n/a |\n",
		},
		{
			name:   "no resources",
			report: []Coverage{{Provider: "hashicorp/awscc", Version: "1.1.0", Unlisted: []string{}}},
			want:   header + "| `hashicorp/awscc` | newest | 1.1.0 | 0 | 0 | 0.0 | - | 0 | 0 | 0 | n/a |\n",
		},
		{
			name: "some not listed, and a pin",
			report: []Coverage{
				{
					Provider: "hashicorp/azurerm", Version: "5.16.0", Resources: 4, ListResources: 2, FirstListRelease: "4.45.0",
					Unlisted: []string{"azurerm_key_vault", "azurerm_lb"}, UnlistedWithRequiredArgs: 1, UnlistedInCatalogue: 2, UnlistedInResourceGraph: intPtr(2),
				},
				{
					Provider: "hashicorp/azurerm", Pin: "< 5.16.0", Version: "5.15.0", Resources: 4, ListResources: 1, FirstListRelease: "4.45.0",
					Unlisted: []string{"azurerm_lb"}, UnlistedInCatalogue: 1, UnlistedInResourceGraph: intPtr(0),
				},
				{Provider: "hashicorp/google", Version: "7.1.0", Resources: 3, ListResources: 1, Unlisted: []string{}},
			},
			want: header +
				"| `hashicorp/azurerm` | newest | 5.16.0 | 4 | 2 | 50.0 | 4.45.0 | 2 | 1 | 2 | 2 |\n" +
				"| `hashicorp/azurerm` | pin `< 5.16.0` | 5.15.0 | 4 | 1 | 25.0 | 4.45.0 | 1 | 0 | 1 | 0 |\n" +
				"| `hashicorp/google` | newest | 7.1.0 | 3 | 1 | 33.3 | - | 0 | 0 | 0 | n/a |\n" +
				"\n<details><summary><code>hashicorp/azurerm</code> 5.16.0 (newest): 2 list resources not listed by arkwarden-import</summary>\n\n" +
				"- `azurerm_key_vault`\n- `azurerm_lb`\n\n</details>\n" +
				"\n<details><summary><code>hashicorp/azurerm</code> 5.15.0 (pin < 5.16.0): 1 list resources not listed by arkwarden-import</summary>\n\n" +
				"- `azurerm_lb`\n\n</details>\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var b strings.Builder
			if err := writeMarkdown(&b, tt.report); err != nil {
				t.Fatal(err)
			}
			if b.String() != tt.want {
				t.Errorf("writeMarkdown() =\n%s\nwant\n%s", b.String(), tt.want)
			}
		})
	}
}

// The preset is the list resources no service lists, that need no argument,
// that the catalogue knows as resources of their own and that no listed
// type writes itself. testdata/preset.golden.json is what the aws catalogue
// makes of the schema below.
func TestGoldenPreset(t *testing.T) {
	cat, err := catalogue.Builtin("aws")
	if err != nil {
		t.Fatal(err)
	}
	s := Schema{
		ListResources: []string{
			"aws_flow_log", "aws_iam_openid_connect_provider", "aws_iam_role", "aws_not_in_the_catalogue",
			"aws_s3_bucket_policy", "aws_secretsmanager_secret_policy", "aws_sqs_queue_policy",
		},
		ListWithRequiredArgs: []string{"aws_s3_bucket_policy"},
	}
	known := Known{Listed: map[string]bool{"aws_iam_role": true, "aws_secretsmanager_secret": true, "aws_sqs_queue": true}}
	got := filepath.Join(t.TempDir(), "preset.json")
	presets := map[string]Preset{"aws": {Version: "6.73.0", Types: presetTypes(s, known, cat)}}
	if err := writePresets(got, presets); err != nil {
		t.Fatal(err)
	}
	have, err := os.ReadFile(got)
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "preset.golden.json")
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(have) != string(want) {
		t.Errorf("preset:\n%s\nwant %s:\n%s", have, golden, want)
	}

	if err := checkPresets(golden, presets); err != nil {
		t.Errorf("current file: %v", err)
	}
	newer := map[string]Preset{"aws": {Version: "6.73.9", Types: presets["aws"].Types}}
	if err := checkPresets(golden, newer); err != nil {
		t.Errorf("a newer release with the same types: %v", err)
	}
	stale := map[string]Preset{"aws": {Version: "6.74.0", Types: []string{"aws_flow_log"}}}
	if err := checkPresets(golden, stale); err == nil || !strings.Contains(err.Error(), "out of date for aws 6.74.0") {
		t.Errorf("stale file: %v", err)
	}
}
