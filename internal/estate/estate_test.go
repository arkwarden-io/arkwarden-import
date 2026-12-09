// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package estate

import (
	"bytes"
	"encoding/json"
	"flag"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/importer"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// The golden files are the ranking of testdata/selection.yaml and the
// inventories of a discover run that listed it. To rewrite them after an
// intended change, run make golden PKG=./internal/estate, and review the
// diff.
const (
	goldenMarkdown = "testdata/estate.golden.md"
	goldenJSON     = "testdata/estate.golden.json"
)

// fakeAWS is what an AWS provider with a few services can list.
func fakeAWS(name string) *ProviderInfo {
	if name != "aws" {
		return nil
	}
	return &ProviderInfo{
		Services: []string{"iam", "kms", "logs", "s3", "sqs", "vpc"},
		ServiceOf: map[string]string{
			"aws_iam_role": "iam", "aws_iam_user": "iam", "aws_kms_key": "kms", "aws_cloudwatch_log_group": "logs",
			"aws_s3_bucket": "s3", "aws_sqs_queue": "sqs", "aws_vpc": "vpc", "aws_security_group": "vpc",
		},
		Types: []string{
			"aws_cloudformation_stack", "aws_cloudwatch_log_group", "aws_iam_role", "aws_iam_user", "aws_kms_key",
			"aws_s3_bucket", "aws_security_group", "aws_sqs_queue", "aws_vpc",
		},
		ScopeOf: func(service, scope string) string {
			if service == "iam" {
				return strings.TrimSuffix(scope, scope[strings.LastIndex(scope, "/")+1:]) + "global"
			}
			return scope
		},
	}
}

// writeInventory saves an inventory, as discover does, with a record that
// holds a secret attribute no code may read.
func writeInventory(t *testing.T, out, name string, inventory map[string]any) {
	t.Helper()
	dir := filepath.Join(out, inventoryDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	inventory["version"] = 2
	inventory["records"] = []map[string]any{{
		"service": "s3", "type": "aws_s3_bucket", "id": "acme-data",
		"attributes": map[string]string{"master_password": "hunter2-attribute"},
	}}
	content, err := json.Marshal(inventory)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
		t.Fatal(err)
	}
}

// fixture returns the output directory of a discover run: the selection file
// of testdata, and one inventory that listed every service but sqs.
func fixture(t *testing.T) (selectionFile, out string) {
	t.Helper()
	out = t.TempDir()
	writeInventory(t, out, "aws-0123456789abcdef.json", map[string]any{
		"provider": "aws", "scope": "aws/123456789012/eu-west-2", "services": []string{"iam", "kms", "logs", "s3", "vpc"},
	})
	return "testdata/selection.yaml", out
}

func fixtureReport(t *testing.T, opts Options) *Report {
	t.Helper()
	path, out := fixture(t)
	in, err := Load(path, out)
	if err != nil {
		t.Fatal(err)
	}
	opts.Provider = fakeAWS
	return Build(in, opts)
}

// TestEveryCatalogueTypeHasATier fails when a type of the catalogue is not in
// the table, and when the table has a type the catalogue doesn't.
func TestEveryCatalogueTypeHasATier(t *testing.T) {
	t.Parallel()
	names, err := catalogue.Providers()
	if err != nil {
		t.Fatal(err)
	}
	all := map[string]bool{}
	for _, name := range names {
		cat, err := catalogue.Builtin(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, typ := range cat.Types() {
			all[typ] = true
			if !Rate(typ).Known {
				t.Errorf("%s has no tier: add it to tiers.txt", typ)
			}
		}
	}
	for _, typ := range RatedTypes() {
		if !all[typ] {
			t.Errorf("tiers.txt has %s, which no built-in catalogue has", typ)
		}
	}
}

func TestRate(t *testing.T) {
	t.Parallel()
	for typ, want := range map[string]struct {
		tier   Tier
		reason string
	}{
		"aws_iam_role":                     {TierCritical, "tier:iam"},
		"azurerm_key_vault":                {TierCritical, "tier:keys"},
		"google_compute_firewall":          {TierCritical, "tier:network_edge"},
		"aws_secretsmanager_secret":        {TierCritical, "tier:secrets"},
		"aws_s3_bucket":                    {TierHigh, "tier:data"},
		"aws_lambda_function":              {TierMedium, "tier:compute"},
		"aws_sqs_queue":                    {TierMedium, "tier:messaging"},
		"aws_vpc":                          {TierMedium, "tier:network"},
		"aws_cloudwatch_log_group":         {TierLow, "tier:observability"},
		"aws_route53_record":               {TierLow, "tier:dns"},
		"aws_ssm_parameter":                {TierHigh, "tier:data"},
		"aws_cloudtrail":                   {TierMedium, "tier:audit"},
		"aws_efs_mount_target":             {TierMedium, "tier:network"},
		"a_type_no_catalogue_has_ever_had": {TierLow, "tier:other"},
	} {
		got := Rate(typ)
		if got.Tier != want.tier || got.Reason() != want.reason {
			t.Errorf("Rate(%s) = %s %s, want %s %s", typ, got.Tier, got.Reason(), want.tier, want.reason)
		}
	}
	if Rate("aws_iam_role").Known != true || Rate("nothing").Known {
		t.Error("Known says whether the table has the type")
	}
}

// The types of one sort are in one kind: every parameter group of a database
// is data, as aws_rds_cluster_parameter_group is.
func TestParameterGroupsAreRatedAlike(t *testing.T) {
	t.Parallel()
	want := Rate("aws_rds_cluster_parameter_group")
	for _, typ := range RatedTypes() {
		if strings.HasSuffix(typ, "_parameter_group") && Rate(typ) != want {
			t.Errorf("Rate(%s) = %+v, want %+v", typ, Rate(typ), want)
		}
	}
}

// Kinds has every kind there is, once, with its tiers in order.
func TestKindsAreInOrder(t *testing.T) {
	t.Parallel()
	if len(Kinds) != len(kinds) {
		t.Fatalf("%d kinds ordered, %d kinds", len(Kinds), len(kinds))
	}
	last := -1
	for _, k := range Kinds {
		tier, ok := kinds[k]
		if !ok {
			t.Fatalf("%s is in Kinds and has no tier", k)
		}
		if order := tierOrder(tier); order < last {
			t.Errorf("%s (%s) comes after a kind of a lower tier", k, tier)
		} else {
			last = order
		}
	}
}

func TestParseTiersRejectsWhatItCannotRead(t *testing.T) {
	t.Parallel()
	for name, content := range map[string]string{
		"a line of one word":     "aws_vpc\n",
		"a kind that isn't one":  "aws_vpc plumbing\n",
		"a type twice":           "aws_vpc network\naws_vpc network\n",
		"a line of three words":  "aws_vpc network extra\n",
		"a comment with a type":  "# aws_vpc network\naws_vpc networking\n",
		"an unknown kind's case": "aws_vpc Network\n",
	} {
		if _, err := parseTiers(content); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	got, err := parseTiers("# a comment\n\naws_vpc network\n")
	if err != nil || len(got) != 1 || got["aws_vpc"].Tier != TierMedium {
		t.Errorf("parseTiers = %v, %v", got, err)
	}
}

// TestScore pins the weights: one place, so that the order doesn't drift.
func TestScore(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		s    Signals
		want int
	}{
		"critical, origin not looked up": {Signals{Tier: TierCritical}, 4},
		"high":                           {Signals{Tier: TierHigh}, 3},
		"medium":                         {Signals{Tier: TierMedium}, 2},
		"low":                            {Signals{Tier: TierLow}, 1},
		"clickops":                       {Signals{Tier: TierLow, Origin: OriginClickOps}, 3},
		"api":                            {Signals{Tier: TierLow, Origin: OriginAPI}, 2},
		"unknown":                        {Signals{Tier: TierLow, Origin: OriginUnknown}, 2},
		"other iac":                      {Signals{Tier: TierHigh, Origin: OriginOtherIaC}, 3},
		"iac":                            {Signals{Tier: TierHigh, Origin: OriginIaC}, 3},
		"changed in 14 days":             {Signals{Tier: TierMedium, ChangedRecently: true}, 3},
		"everything":                     {Signals{Tier: TierCritical, Origin: OriginClickOps, ChangedRecently: true}, 7},
	} {
		if got := Score(tc.s); got != tc.want {
			t.Errorf("%s: Score = %d, want %d", name, got, tc.want)
		}
	}
}

func TestCounts(t *testing.T) {
	t.Parallel()
	r := fixtureReport(t, Options{})
	want := Counts{Listed: 18, Managed: 4, OtherIaC: 2, Unmanaged: 9, CloudManaged: 2, Excluded: 1}
	got := r.Totals
	got.CoveragePercent = nil
	if got != want {
		t.Errorf("totals = %+v, want %+v", got, want)
	}
	// 4 managed of 4 + 2 + 9 that are neither the cloud's nor left out.
	if p := r.Totals.CoveragePercent; p == nil || *p != 26.7 {
		t.Errorf("coverage = %v, want 26.7", p)
	}
	if want := (TierCounts{Critical: 5, High: 2, Medium: 1, Low: 1}); r.UnmanagedByTier != want {
		t.Errorf("unmanaged by tier = %+v, want %+v", r.UnmanagedByTier, want)
	}
	if len(r.Ranking) != 9 {
		t.Errorf("ranking has %d, want all 9", len(r.Ranking))
	}
}

func TestNoCoverageWithoutAnythingToCount(t *testing.T) {
	t.Parallel()
	in := &Input{Entries: []selection.Resource{{Type: "aws_vpc", ID: "vpc-1", Scope: "aws/1/eu-west-2", Reason: "default VPC"}}}
	r := Build(in, Options{})
	if r.Totals.CoveragePercent != nil || r.Scopes[0].CoveragePercent != nil {
		t.Error("a scope of only cloud-managed resources has a coverage")
	}
	var b bytes.Buffer
	if err := r.Write(&b, FormatJSON); err != nil || !strings.Contains(b.String(), `"coverage_percent": null`) {
		t.Errorf("coverage_percent is not null: %v\n%s", err, b.String())
	}
}

func TestRankingOrder(t *testing.T) {
	t.Parallel()
	r := fixtureReport(t, Options{})
	var got []string
	for _, x := range r.Ranking {
		got = append(got, string(x.Tier)+" "+x.Type+" "+x.ID)
	}
	want := []string{
		"critical aws_iam_role deploy-role",
		"critical google_service_account projects/acme-prod/serviceAccounts/ci@acme-prod.iam.gserviceaccount.com",
		"critical aws_iam_user alice",
		"critical aws_kms_key 1234abcd-12ab-34cd-56ef-1234567890ab",
		"critical aws_security_group sg-0aaa",
		"high aws_s3_bucket acme-data",
		"high google_storage_bucket acme-exports",
		"medium aws_vpc vpc-0222",
		"low aws_cloudwatch_log_group /aws/lambda/export",
	}
	if !slices.Equal(got, want) {
		t.Errorf("ranking:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	for i, x := range r.Ranking {
		if x.Rank != i+1 {
			t.Errorf("ranking[%d].Rank = %d", i, x.Rank)
		}
	}
}

func TestTopAndScope(t *testing.T) {
	t.Parallel()
	r := fixtureReport(t, Options{Top: 3})
	if len(r.Ranking) != 3 || r.Totals.Unmanaged != 9 {
		t.Errorf("top 3: %d ranked of %d unmanaged", len(r.Ranking), r.Totals.Unmanaged)
	}
	r = fixtureReport(t, Options{Scopes: []string{"aws/123456789012/*"}})
	if len(r.Scopes) != 2 || r.Totals.Listed != 15 || len(r.Ranking) != 7 {
		t.Errorf("aws scopes: %d scopes, %d listed, %d ranked", len(r.Scopes), r.Totals.Listed, len(r.Ranking))
	}
	r = fixtureReport(t, Options{Scopes: []string{"aws/123456789012/global", "google/acme-prod/europe-west2"}})
	if len(r.Scopes) != 2 || r.Totals.Listed != 7 {
		t.Errorf("two scopes: %d scopes, %d listed", len(r.Scopes), r.Totals.Listed)
	}
	r = fixtureReport(t, Options{Scopes: []string{"azure/*"}})
	if len(r.Scopes) != 0 || len(r.Ranking) != 0 || r.Totals.Listed != 0 {
		t.Errorf("no match: %+v", r.Totals)
	}
}

// TestDeterministic: the same listing in any order is the same report.
func TestDeterministic(t *testing.T) {
	t.Parallel()
	path, out := fixture(t)
	in, err := Load(path, out)
	if err != nil {
		t.Fatal(err)
	}
	render := func(in *Input, format string) string {
		var b bytes.Buffer
		if err := Build(in, Options{Top: 5, Provider: fakeAWS}).Write(&b, format); err != nil {
			t.Fatal(err)
		}
		return b.String()
	}
	for _, format := range Formats {
		want := render(in, format)
		rng := rand.New(rand.NewPCG(1, 2))
		for range 20 {
			shuffled := &Input{Entries: slices.Clone(in.Entries), Listings: slices.Clone(in.Listings)}
			rng.Shuffle(len(shuffled.Entries), func(i, j int) { shuffled.Entries[i], shuffled.Entries[j] = shuffled.Entries[j], shuffled.Entries[i] })
			if got := render(shuffled, format); got != want {
				t.Fatalf("%s differs with the entries in another order:\n%s\nwant:\n%s", format, got, want)
			}
		}
	}
}

func TestGolden(t *testing.T) {
	t.Parallel()
	r := fixtureReport(t, Options{Top: 6})
	for file, format := range map[string]string{goldenMarkdown: FormatMarkdown, goldenJSON: FormatJSON} {
		var b bytes.Buffer
		if err := r.Write(&b, format); err != nil {
			t.Fatal(err)
		}
		if *update {
			if err := os.WriteFile(file, b.Bytes(), 0o644); err != nil {
				t.Fatal(err)
			}
			continue
		}
		want, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if string(want) != b.String() {
			t.Errorf("%s is out of date: run make golden PKG=./internal/estate, and review the diff.\ngot:\n%s", file, b.String())
		}
	}
}

func TestWriteRejectsAnotherFormat(t *testing.T) {
	t.Parallel()
	if err := (&Report{}).Write(&bytes.Buffer{}, "yaml"); err == nil || !strings.Contains(err.Error(), "markdown or json") {
		t.Errorf("error = %v", err)
	}
}

// TestNothingFromTagsOrAttributesGetsIn: neither a resource's tags in the
// selection file nor the attributes of a saved inventory reach the report.
func TestNothingFromTagsOrAttributesGetsIn(t *testing.T) {
	t.Parallel()
	r := fixtureReport(t, Options{Top: 0})
	in, err := Load("testdata/selection.yaml", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	in.Entries[0].Tags = map[string]string{"password": "hunter2-tag"}
	for _, format := range Formats {
		var b bytes.Buffer
		if err := r.Write(&b, format); err != nil {
			t.Fatal(err)
		}
		if err := Build(in, Options{}).Write(&b, format); err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"hunter2-attribute", "hunter2-tag"} {
			if strings.Contains(b.String(), secret) {
				t.Errorf("%s holds %s", format, secret)
			}
		}
	}
}

// TestMarkdownEscapesWhatTheCloudSays: names and IDs can't end a table row,
// hide text in an HTML comment or mention anyone.
func TestMarkdownEscapesWhatTheCloudSays(t *testing.T) {
	t.Parallel()
	in := &Input{Entries: []selection.Resource{{
		Type: "aws_s3_bucket", ID: "a|b\n| injected |", Name: "<!-- hide --> @someone [x](http://example.test)", Scope: "aws/1/eu-west-2", Include: true,
	}}}
	md := Build(in, Options{}).Markdown()
	if strings.Contains(md, "\n| injected") {
		t.Errorf("a row of the table is the ID's:\n%s", md)
	}
	if got := strings.Count(md, "\n| 1 |"); got != 1 {
		t.Errorf("%d rows for the one resource:\n%s", got, md)
	}
}

func TestOnlyTheRankingHasResources(t *testing.T) {
	t.Parallel()
	in := &Input{Entries: []selection.Resource{{Type: "aws_vpc", ID: "vpc-1", Scope: "aws/1/eu-west-2", Include: true}}}
	if md := Build(in, Options{}).Markdown(); !strings.Contains(md, "## Ranking") {
		t.Errorf("no ranking:\n%s", md)
	}
	in = &Input{Entries: []selection.Resource{{Type: "aws_vpc", ID: "vpc-1", Scope: "aws/1/eu-west-2", Reason: "already managed by Terraform (a.tfstate)"}}}
	if md := Build(in, Options{}).Markdown(); strings.Contains(md, "## Ranking") || !strings.Contains(md, "coverage 100%") {
		t.Errorf("a ranking of nothing:\n%s", md)
	}
	if md := Build(&Input{}, Options{}).Markdown(); !strings.Contains(md, "No resources were listed.") {
		t.Errorf("nothing listed:\n%s", md)
	}
}

// The constants of the saved inventories are the importer's.
func TestInventoryFormatIsTheImporters(t *testing.T) {
	t.Parallel()
	if inventoryVersion != importer.InventoryVersion {
		t.Errorf("inventoryVersion %d, want the importer's %d", inventoryVersion, importer.InventoryVersion)
	}
	if inventoryListFile != importer.InventoryListFile {
		t.Errorf("inventoryListFile %s, want the importer's %s", inventoryListFile, importer.InventoryListFile)
	}
	if want := filepath.Join(importer.CheckpointDir, "inventory"); inventoryDir != want {
		t.Errorf("inventoryDir %s, want %s", inventoryDir, want)
	}
}

// With --top, a ranking of one kind doesn't fill with one scope: each takes
// a turn, by type and ID, before any has a second.
func TestRankingTakesScopesInTurn(t *testing.T) {
	t.Parallel()
	entry := func(scope, typ, id string) selection.Resource {
		return selection.Resource{Scope: scope, Type: typ, ID: id, Include: true}
	}
	in := &Input{Entries: []selection.Resource{
		entry("aws/1/global", "aws_iam_role", "a"), entry("aws/1/global", "aws_iam_role", "b"), entry("aws/1/global", "aws_iam_role", "c"),
		entry("aws/2/global", "aws_iam_role", "d"), entry("aws/2/global", "aws_iam_role", "e"),
		entry("azure/sub/all", "azurerm_role_assignment", "f"),
		entry("aws/1/eu-west-2", "aws_kms_key", "k"),
		entry("aws/1/eu-west-2", "aws_s3_bucket", "s"),
	}}
	ids := func(top int) string {
		var got []string
		for _, x := range Build(in, Options{Top: top}).Ranking {
			got = append(got, x.ID)
		}
		return strings.Join(got, " ")
	}
	// iam: a, d (type aws_iam_role) and f in the first turn, ordered by type
	// then ID; b and e in the second; c in the third. Then keys, then data.
	if got, want := ids(0), "a d f b e c k s"; got != want {
		t.Errorf("ranking = %s, want %s", got, want)
	}
	if got, want := ids(3), "a d f"; got != want {
		t.Errorf("top 3 = %s, want %s: every cloud and account in it", got, want)
	}
	// A kind comes before the turns of the next: the key follows the last
	// of the roles.
	if got := ids(7); !strings.HasSuffix(got, "c k") {
		t.Errorf("top 7 = %s", got)
	}
}

// In the fixture, the two highest of the ranking are of two clouds, where by
// type and ID alone both would be AWS.
func TestTopShowsMoreThanOneCloud(t *testing.T) {
	t.Parallel()
	r := fixtureReport(t, Options{Top: 2})
	clouds := map[string]bool{}
	for _, x := range r.Ranking {
		clouds[strings.SplitN(x.Scope, "/", 2)[0]] = true
	}
	if len(r.Ranking) != 2 || len(clouds) != 2 {
		t.Errorf("top 2 = %+v, want two clouds", r.Ranking)
	}
}
