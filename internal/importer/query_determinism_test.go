// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/hclfile"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// queryResources are what terraform query listed: several types, one name
// shared by two resources of a type, identities of different keys, and
// the query service's resources next to another service's.
func queryResources() map[string][]harvest.Resource {
	id := func(typ, name string, kv ...string) harvest.Resource {
		identity := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			identity[kv[i]] = kv[i+1]
		}
		return harvest.RecordIdentity(identity, name, typ, "aws")
	}
	const account = "123456789012"
	return map[string][]harvest.Resource{
		harvest.QueryService: {
			id("aws_cloudwatch_log_group", "/app/logs", "account_id", account, "name", "/app/logs", "region", "eu-west-2"),
			id("aws_cloudwatch_log_group", "/app/logs", "account_id", account, "name", "/app/logs", "region", "eu-west-1"),
			id("aws_cloudwatch_log_group", "/app/audit", "account_id", account, "name", "/app/audit", "region", "eu-west-2"),
			id("aws_cloudwatch_log_group", "/aws/lambda/job", "account_id", account, "name", "/aws/lambda/job", "region", "eu-west-2"),
			id("aws_ebs_volume", "vol-0a1", "id", "vol-0a1", "region", "eu-west-2"),
			id("aws_ebs_volume", "vol-0b2", "id", "vol-0b2", "region", "eu-west-2"),
			id("aws_ebs_volume", "vol-0c3", "id", "vol-0c3", "region", "eu-west-2"),
			id("aws_ecr_repository", "shop/api", "name", "shop/api", "region", "eu-west-2"),
			id("aws_ecr_repository", "shop/web", "name", "shop/web", "region", "eu-west-2"),
			id("aws_sqs_queue", "jobs", "account_id", account, "name", "jobs", "region", "eu-west-2", "url", "https://sqs.eu-west-2.amazonaws.com/123456789012/jobs"),
			// A comma and an equals sign, which IdentityID escapes.
			id("aws_sqs_queue", "odd", "account_id", account, "name", "a,b=c", "region", "eu-west-2"),
		},
		"vpc": {
			harvest.RecordBare("vpc-0abc1234", "main", "aws_vpc", "aws"),
			harvest.RecordBare("vpc-0def5678", "other", "aws_vpc", "aws"),
		},
	}
}

// shuffled returns resources with each service's list in the order the
// seeded generator makes.
func shuffled(resources map[string][]harvest.Resource, rng *rand.Rand) map[string][]harvest.Resource {
	out := make(map[string][]harvest.Resource, len(resources))
	for service, list := range resources {
		list = slices.Clone(list)
		rng.Shuffle(len(list), func(i, j int) { list[i], list[j] = list[j], list[i] })
		out[service] = list
	}
	return out
}

// whatQueryWrites writes, from resources, what an import of them does
// before Terraform runs: the selection file discover writes, the
// imports of a selection file that leaves one out and the resources it
// leaves out, and the import blocks of the whole root, each with the
// label the engine gives it once its names are unique. It returns them
// as text.
func whatQueryWrites(t *testing.T, resources map[string][]harvest.Resource) (selectionFile, left, imports string) {
	t.Helper()
	listed := listing{resources: resources}
	cat := catalogue.MustBuiltin("aws")
	importID := importIDFunc(cat)

	run := NewRun()
	run.options = Options{Mode: ModeDiscover, Selection: filepath.Join(t.TempDir(), "selection.yaml")}
	run.addDiscovered(listed, sourcesOf(t, listed, nil), "aws/123456789012/eu-west-2", importID)
	if err := run.writeSelection(false); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(run.options.Selection)
	if err != nil {
		t.Fatal(err)
	}

	// Import again with a selection file that leaves one volume and one
	// log group out.
	f := &selection.File{Version: selection.Version, Defaults: selection.Defaults{Include: true}, Resources: []selection.Resource{
		{Type: "aws_ebs_volume", ID: "id=vol-0b2,region=eu-west-2", Scope: "aws/123456789012/eu-west-2"},
		{Type: "aws_cloudwatch_log_group", ID: "account_id=123456789012,name=/app/audit,region=eu-west-2", Scope: "aws/123456789012/eu-west-2"},
	}}
	selected, external := NewRun().selectResources(listed, sourcesOf(t, listed, nil), f, "aws/123456789012/eu-west-2", "", importID)
	var out strings.Builder
	for _, e := range external {
		out.WriteString(e.Type + " " + e.ID + " " + e.Name + "\n")
	}

	blocks := importBlocks{provider: "aws", cat: cat, importID: importID, nameOf: resourceNames("", listed, selected), fileOf: noFile}
	byDir, _ := importsByDir(blocks, selected, func(string, harvest.Resource) string { return "root" })
	return string(written), out.String(), importsText(t, byDir["root"])
}

// importsText renders imports as the engine writes them: labelled from
// their names, made unique in ID order, as engine.relabelled does.
func importsText(t *testing.T, imports []rootfile.Import) string {
	t.Helper()
	slices.SortFunc(imports, func(a, b rootfile.Import) int {
		return strings.Compare(a.Type+"\x00"+a.ID, b.Type+"\x00"+b.ID)
	})
	seen := map[string]int{}
	for i := range imports {
		label := hclfile.Label(imports[i].Name)
		key := imports[i].Type + "." + label
		if seen[key]++; seen[key] > 1 {
			label += "_" + string(rune('0'+seen[key]))
		}
		imports[i].Name = label
	}
	text, err := rootfile.ImportsFile(imports)
	if err != nil {
		t.Fatal(err)
	}
	return string(text)
}

// What the selection file and the import blocks hold of what terraform
// query listed doesn't depend on the order it listed it in.
func TestQueryResultsInAnyOrderWriteTheSameFiles(t *testing.T) {
	t.Parallel()
	resources := queryResources()
	wantSelection, wantLeft, wantImports := whatQueryWrites(t, resources)
	for _, want := range []string{"id=vol-0a1,region=eu-west-2", `name=a\,b=c`} {
		if !strings.Contains(wantSelection, want) {
			t.Fatalf("the selection file lacks %q:\n%s", want, wantSelection)
		}
	}
	if !strings.Contains(wantImports, "identity = {") || !strings.Contains(wantLeft, "aws_ebs_volume id=vol-0b2,region=eu-west-2") {
		t.Fatalf("not what the test is about:\n%s\n%s", wantLeft, wantImports)
	}
	rng := rand.New(rand.NewPCG(7, 11))
	for i := range 20 {
		gotSelection, gotLeft, gotImports := whatQueryWrites(t, shuffled(resources, rng))
		if gotSelection != wantSelection {
			t.Errorf("shuffle %d: the selection file differs:\n%s\nwant:\n%s", i, gotSelection, wantSelection)
		}
		if gotLeft != wantLeft {
			t.Errorf("shuffle %d: left out:\n%s\nwant:\n%s", i, gotLeft, wantLeft)
		}
		if gotImports != wantImports {
			t.Errorf("shuffle %d: the import blocks differ:\n%s\nwant:\n%s", i, gotImports, wantImports)
		}
	}
}
