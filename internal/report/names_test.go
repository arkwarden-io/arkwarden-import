// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package report

import (
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/nomenclature"
)

func namingPolicy(t *testing.T, doc string) *nomenclature.Policy {
	t.Helper()
	p := &nomenclature.Policy{}
	if err := yaml.Unmarshal([]byte(doc), p); err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	return p
}

// namesReport records one root importing the resources in imported, with
// the names the gate's plan showed, judges them by policy (nil for none)
// and returns the report's names.
func namesReport(t *testing.T, policy *nomenclature.Policy, imported []rootfile.Import, names map[string]nomenclature.Named) *Names {
	t.Helper()
	r := &Report{}
	r.SetNaming(policy)
	r.AddDirectory("azure/sub/uksouth", "azure/sub/uksouth", &engine.Result{Imported: imported, Names: names})
	r.Finish(nil, nil, false)
	if r.Names == nil {
		t.Fatal("no names")
	}
	return r.Names
}

func TestNamesJudgesByTheVendorsRule(t *testing.T) {
	t.Parallel()
	imported := []rootfile.Import{
		{Type: "azurerm_storage_account", Name: "bad", ID: "/subscriptions/0/sa/Bad_Name"},
		{Type: "azurerm_storage_account", Name: "good", ID: "/subscriptions/0/sa/stgood"},
		{Type: "azurerm_resource_group", Name: "unread", ID: "/subscriptions/0/rg/unread"},
		{Type: "azurerm_active_directory_domain_service", Name: "words", ID: "/subscriptions/0/ds/x"},
		{Type: "google_compute_network", Name: "vpc", ID: "projects/p/global/networks/net"},
		{Type: "aws_instance", Name: "web", ID: "i-1"},
		{Type: "aws_s3_bucket", Name: "legacy", ID: "My_Legacy"},
		{Type: "azapi_resource", Name: "other", ID: "/subscriptions/0/x"},
	}
	names := map[string]nomenclature.Named{
		"azurerm_storage_account.bad":                   {Name: "Bad_Name", Abbreviation: "st"},
		"azurerm_storage_account.good":                  {Name: "stgood", Abbreviation: "st"},
		"azurerm_active_directory_domain_service.words": {Name: "x"},
		"google_compute_network.vpc":                    {Name: "net", Abbreviation: "vpc"},
		"aws_instance.web":                              {Name: "web-1"},
		"aws_s3_bucket.legacy":                          {Name: "My_Legacy"},
		"azapi_resource.other":                          {Name: "other"},
	}
	got := namesReport(t, nil, imported, names)

	wantClouds := []NameCloud{
		{Cloud: "azure", Imported: 4, Judged: 2, NotJudged: 2},
		{Cloud: "google", Imported: 1, Judged: 1, NotJudged: 0},
		{Cloud: "aws", Imported: 2, Judged: 1, NotJudged: 1},
	}
	if !reflect.DeepEqual(got.Clouds, wantClouds) {
		t.Errorf("clouds:\n got %+v\nwant %+v", got.Clouds, wantClouds)
	}
	if len(got.Invalid) != 2 {
		t.Fatalf("invalid: %+v", got.Invalid)
	}
	first, second := got.Invalid[0], got.Invalid[1]
	if first.Address != "aws_s3_bucket.legacy" || second.Address != "azurerm_storage_account.bad" {
		t.Errorf("invalid, sorted by root and address: %+v", got.Invalid)
	}
	if second.Name != "Bad_Name" || second.Type != "azurerm_storage_account" || second.ID != "/subscriptions/0/sa/Bad_Name" || second.Root != "azure/sub/uksouth" || len(second.Reasons) != 1 || !strings.Contains(second.Reasons[0], "character rule") {
		t.Errorf("invalid name: %+v", second)
	}
	if got.OffConvention == nil || len(got.OffConvention) != 0 || got.Pattern != "" || len(got.Presets) != 0 {
		t.Errorf("no convention: %+v %q %v", got.OffConvention, got.Pattern, got.Presets)
	}
	for _, c := range got.Clouds {
		if c.ConventionJudged != 0 || c.ConventionNotJudged != 0 {
			t.Errorf("no convention, yet %s has convention counts: %+v", c.Cloud, c)
		}
	}
}

func TestNamesJudgesByTheTeamsPattern(t *testing.T) {
	t.Parallel()
	policy := namingPolicy(t, `
pattern: "{abbr}-{workload}-{env}-{region}"
env: [dev, prod]
regions: { uksouth: uks }
exempt: ["azurerm_key_vault.legacy"]
`)
	imported := []rootfile.Import{
		{Type: "azurerm_key_vault", Name: "ok", ID: "1"},
		{Type: "azurerm_key_vault", Name: "off", ID: "2"},
		{Type: "azurerm_key_vault", Name: "legacy", ID: "3"},
		{Type: "azurerm_key_vault", Name: "noname", ID: "4"},
		{Type: "aws_s3_bucket", Name: "logs", ID: "logs"},
	}
	names := map[string]nomenclature.Named{
		"azurerm_key_vault.ok":     {Name: "kv-app-prod-uks", Abbreviation: "kv", Location: "uksouth"},
		"azurerm_key_vault.off":    {Name: "kv-app-test-uks", Abbreviation: "kv", Location: "uksouth"},
		"azurerm_key_vault.legacy": {Name: "Legacy_KV!", Abbreviation: "kv", Location: "uksouth"},
		"aws_s3_bucket.logs":       {Name: "logs"},
	}
	got := namesReport(t, policy, imported, names)
	if got.Pattern != "{abbr}-{workload}-{env}-{region}" {
		t.Errorf("pattern %q", got.Pattern)
	}
	if len(got.OffConvention) != 1 || got.OffConvention[0].Address != "azurerm_key_vault.off" || got.OffConvention[0].Name != "kv-app-test-uks" || !strings.Contains(got.OffConvention[0].Problem, "convention") {
		t.Errorf("off the pattern: %+v", got.OffConvention)
	}
	// The exempt vault is judged by neither the vendor nor the team.
	if len(got.Invalid) != 0 {
		t.Errorf("invalid: %+v", got.Invalid)
	}
	want := []NameCloud{
		{Cloud: "azure", Imported: 4, Judged: 2, NotJudged: 2, ConventionJudged: 2, ConventionNotJudged: 2},
		{Cloud: "aws", Imported: 1, Judged: 1, NotJudged: 0, ConventionJudged: 0, ConventionNotJudged: 1},
	}
	if !reflect.DeepEqual(got.Clouds, want) {
		t.Errorf("clouds:\n got %+v\nwant %+v", got.Clouds, want)
	}
}

// A report of an import that found nothing to judge has the lists, empty.
func TestNamesOfAnEmptyReport(t *testing.T) {
	t.Parallel()
	r := &Report{}
	r.Finish(nil, nil, false)
	if r.Names == nil || r.Names.Clouds == nil || r.Names.Invalid == nil || r.Names.OffConvention == nil {
		t.Errorf("names %+v: want empty lists, never nil", r.Names)
	}
}

// What was imported in two reports of one run, merged, is judged once.
func TestNamesMerge(t *testing.T) {
	t.Parallel()
	one, two := &Report{}, &Report{}
	two.SetNaming(namingPolicy(t, `pattern: "{workload}-{env}"`))
	imp := []rootfile.Import{{Type: "aws_s3_bucket", Name: "logs", ID: "logs"}}
	one.AddDirectory("aws/1/a", "aws/1/a", &engine.Result{Imported: imp, Names: map[string]nomenclature.Named{"aws_s3_bucket.logs": {Name: "Logs_X"}}})
	two.AddDirectory("aws/1/b", "aws/1/b", &engine.Result{Imported: imp, Names: map[string]nomenclature.Named{"aws_s3_bucket.logs": {Name: "logs.prod"}}})
	one.Merge(two)
	one.Finish(nil, nil, false)
	if len(one.Names.Invalid) != 1 || one.Names.Invalid[0].Root != "aws/1/a" || len(one.Names.OffConvention) != 2 {
		t.Errorf("names: %+v", one.Names)
	}
}

func TestNamesMarkdown(t *testing.T) {
	t.Parallel()
	policy := namingPolicy(t, `pattern: "{workload}-{env}"`)
	imported := []rootfile.Import{{Type: "aws_s3_bucket", Name: "legacy", ID: "My_Legacy"}, {Type: "aws_s3_bucket", Name: "off", ID: "off_x"}}
	names := map[string]nomenclature.Named{"aws_s3_bucket.legacy": {Name: "My_Legacy"}, "aws_s3_bucket.off": {Name: "off_x"}}
	r := &Report{}
	r.SetNaming(policy)
	r.AddDirectory("aws/1/a", "aws/1/a", &engine.Result{Imported: imported, Names: names})
	r.Finish(nil, nil, false)
	md := r.Markdown()
	for _, want := range []string{"## Names", "`aws_s3_bucket.legacy`", "My_Legacy", "character rule", "{workload}-{env}", "| aws | 2 | 2 | 0 |"} {
		if !strings.Contains(md, want) {
			t.Errorf("report.md lacks %q:\n%s", want, md)
		}
	}
	// With nothing to say, there is no section.
	quiet := &Report{}
	quiet.AddDirectory("aws/1/a", "aws/1/a", &engine.Result{Imported: imported[:1], Names: map[string]nomenclature.Named{"aws_s3_bucket.legacy": {Name: "fine-name"}}})
	quiet.Finish(nil, nil, false)
	if strings.Contains(quiet.Markdown(), "## Names") {
		t.Error("a section without a name to list")
	}
}

// A name the cloud shows is text from outside: it is shortened in the
// report, whatever its length.
func TestNamesAreShortened(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("N", 3000)
	got := namesReport(t, nil, []rootfile.Import{{Type: "aws_s3_bucket", Name: "x", ID: "x"}}, map[string]nomenclature.Named{"aws_s3_bucket.x": {Name: long}})
	if len(got.Invalid) != 1 || len([]rune(got.Invalid[0].Name)) > maxReportedName+1 {
		t.Errorf("name of %d characters", len([]rune(got.Invalid[0].Name)))
	}
}
