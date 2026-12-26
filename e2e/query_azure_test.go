// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

//go:build e2e && (!minimal || azure)

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arkwarden-io/arkwarden-import/internal/cli"
	"github.com/arkwarden-io/arkwarden-import/internal/engine/rootfile"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
	"github.com/arkwarden-io/arkwarden-import/internal/tfquery"
)

// queryResourceGroup is the resource group testdata/azure-query creates
// its resources in, which no other test uses.
const queryResourceGroup = "arkwarden-import-e2e-query"

// queryTagRules includes the application security groups tagged tier=web
// and excludes those tagged tier=db. Neither rule names a resource, so
// only their tags, which Terraform's list resources don't return, decide.
const queryTagRules = `version: 1
defaults:
  include: false
rules:
  - include: { type: azurerm_application_security_group, tags: { tier: web } }
  - exclude: { type: azurerm_application_security_group, tags: { tier: db } }
resources: []
`

// TestAzureQuery creates two application security groups in floci-az
// (testdata/azure-query) and takes one through the query service, which
// lists it through Terraform's list resources (see checkQueryRoundTrip).
// It then imports by queryTagRules, with the tags the service reads from
// Resource Graph, and lists the groups with resource_graph. floci-az lists
// network resources by resource group only, so the query service lists the
// group --resource-group names, which its list blocks then name. Last, it
// reports how listers and list resources differ (see
// reportListersAgainstQuery).
func TestAzureQuery(t *testing.T) {
	host := os.Getenv(azureMetadataHostEnv)
	if host == "" {
		skipUnconfigured(t, azureMetadataHostEnv+" is not set; start floci-az in e2e/compose.yaml")
	}
	if !isLoopback("https://" + host) {
		t.Fatalf("%s=%s: the test creates resources, so it only runs against a local emulator", azureMetadataHostEnv, host)
	}
	isolateAzureConfig(t, host)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	defer cancel()
	cache := t.TempDir()
	_, binary := e2eEngine(t)
	execPath, err := binary.Find(ctx, "", filepath.Join(cache, binary.Name))
	if err != nil {
		t.Fatal(err)
	}
	plugins := pluginCacheDir(cache)
	seed(ctx, t, "azure-query", execPath, plugins)

	scope := []string{"--resource-group=" + queryResourceGroup}
	checkQueryRoundTrip(ctx, t, queryRoundTrip{
		command:  "azure",
		scope:    scope,
		typ:      "azurerm_application_security_group",
		identity: map[string]string{"resource_group_name": queryResourceGroup, "name": "arkwarden-import-e2e-query-web"},
		file:     "network.tf",
		plugins:  plugins,
	})
	checkQueryTagRules(ctx, t, scope, plugins)
	checkResourceGraphListing(ctx, t, scope)
	queryPath, err := tfquery.Binary().Find(ctx, "", filepath.Join(plugins, "terraform"))
	if err != nil {
		t.Fatal(err)
	}
	reportListersAgainstQuery(ctx, t, queryPath, plugins, queryComparison{
		emulator: "floci-az",
		types: map[string]string{
			"azurerm_network_security_group": "network_security_group",
			"azurerm_public_ip":              "public_ip",
			"azurerm_user_assigned_identity": "managed_identity",
			"azurerm_virtual_network":        "resource_graph",
		},
		command: "azure",
		scope:   scope,
		request: tfquery.Request{
			Provider: rootfile.Provider{
				Name: "azurerm", Source: "hashicorp/azurerm", Version: "5.15.0",
				Config: map[string]interface{}{"features": map[string]interface{}{}},
			},
			ProviderName: "azure",
			// The list blocks of the types floci-az lists by resource
			// group only name the group, as with --resource-group.
			Config: map[string]string{"resource_group_name": queryResourceGroup},
			InScope: func(identity map[string]string) bool {
				return strings.EqualFold(identity["resource_group_name"], queryResourceGroup)
			},
		},
	})
}

// checkQueryTagRules imports the query service's application security
// groups by queryTagRules: the web one alone, the db one left out by the
// exclude rule. With their tags unread, both would be left out as such.
func checkQueryTagRules(ctx context.Context, t *testing.T, scope []string, plugins string) {
	t.Helper()
	execPath, err := tfquery.Binary().Find(ctx, "", filepath.Join(plugins, "terraform"))
	if err != nil {
		t.Fatal(err)
	}
	rules := filepath.Join(t.TempDir(), "selection.yaml")
	if err := os.WriteFile(rules, []byte(queryTagRules), 0o644); err != nil {
		t.Fatal(err)
	}
	out := t.TempDir()
	root := cli.NewCmdRoot()
	root.SetArgs(append([]string{
		"import", "azure", "--engine=terraform", "--terraform-path=" + execPath, "--out=" + out, "--selection=" + rules,
		"--services=" + harvest.QueryService, "--query-types=azurerm_application_security_group",
	}, scope...))
	if err := root.ExecuteContext(ctx); err != nil {
		t.Fatalf("import azure by tag rules: %v", err)
	}
	coverage := coverageOf(t, out)
	var imported []string
	for _, d := range coverage.Directories {
		for _, r := range d.Imported {
			imported = append(imported, r.ID)
		}
	}
	if len(imported) != 1 || !strings.Contains(imported[0], "arkwarden-import-e2e-query-web") {
		t.Errorf("tag rules imported %v, want the web group alone", imported)
	}
	if len(coverage.Excluded) != 1 || !strings.Contains(coverage.Excluded[0].ID, "arkwarden-import-e2e-query-db") ||
		coverage.Excluded[0].Reason != report.ReasonSelectionRule {
		t.Errorf("tag rules left out %+v, want the db group, by the exclude rule", coverage.Excluded)
	}
}

// checkResourceGraphListing checks that resource_graph lists the
// application security groups, with their tags, on floci-az.
func checkResourceGraphListing(ctx context.Context, t *testing.T, scope []string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "selection.yaml")
	root := cli.NewCmdRoot()
	root.SetArgs(append([]string{"discover", "azure", "--pick=false", "--out=" + t.TempDir(), "--selection=" + path, "--services=resource_graph"}, scope...))
	if err := root.ExecuteContext(ctx); err != nil {
		t.Fatalf("discover azure --services=resource_graph: %v", err)
	}
	f, err := selection.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	tiers := map[string]bool{}
	for _, r := range f.Resources {
		if r.Type == "azurerm_application_security_group" {
			tiers[r.Tags["tier"]] = true
		}
	}
	if !tiers["web"] || !tiers["db"] {
		t.Errorf("resource_graph lists %+v, want both application security groups with their tier tags", f.Resources)
	}
}
