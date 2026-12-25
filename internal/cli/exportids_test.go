// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/cli/providers"
	"github.com/arkwarden-io/arkwarden-import/internal/export"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// For every type a lister or the catalogue has, the IDs the OCSF inventory
// gives a resource of it find it again: on the ignore list either one does,
// and a team's rule by the import ID, which is the second ID (uid_alt)
// where the first is the cloud's own.
func TestExportedIDsFindEveryType(t *testing.T) {
	t.Parallel()
	for name, cloud := range map[string]struct{ catalogue, scope, provider, account string }{
		"aws":    {"aws", "aws/123456789012/eu-west-2", "AWS", "123456789012"},
		"azure":  {"azurerm", "azurerm/0a1b2c3d-1111-4222-8333-444455556666/westeurope", "Azure", "0a1b2c3d-1111-4222-8333-444455556666"},
		"google": {"google", "google/e2e-project/global", "GCP", "e2e-project"},
	} {
		provider := providers.New(name)
		if provider == nil {
			t.Skipf("built without %s", name)
		}
		cat, err := catalogue.Builtin(cloud.catalogue)
		if err != nil {
			t.Fatal(err)
		}
		types := map[string]bool{}
		for typ := range provider.Profile().ListedTypes {
			types[typ] = true
		}
		for _, typ := range cat.Types() {
			types[typ] = true
		}
		if len(types) == 0 {
			t.Fatalf("%s: no types", name)
		}

		// One resource of each type with an ID of the cloud's own, and one
		// without.
		directory := report.Directory{Path: name, Scope: cloud.scope}
		for _, typ := range slices.Sorted(maps.Keys(types)) {
			directory.Imported = append(directory.Imported,
				report.Resource{Address: typ + ".both", ID: "import-" + typ, CloudID: "cloud-" + typ},
				report.Resource{Address: typ + ".one", ID: "only-" + typ})
		}
		out := t.TempDir()
		r := &report.Report{Directories: []report.Directory{directory}, Provider: report.Provider{Source: "hashicorp/" + cloud.catalogue}}
		r.Finish(map[string]int{}, nil, false)
		if err := r.WriteFiles(out); err != nil {
			t.Fatal(err)
		}
		content, err := export.Build(export.Options{Out: out, Document: export.DocOCSFInventory})
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Events []struct {
				Resources []struct {
					Type string `json:"type"`
					UID  string `json:"uid"`
					Alt  string `json:"uid_alt"`
				} `json:"resources"`
			} `json:"events"`
		}
		if err := json.Unmarshal(content, &doc); err != nil {
			t.Fatal(err)
		}
		seen := 0
		for _, event := range doc.Events {
			for _, res := range event.Resources {
				seen++
				imported := res.UID
				if res.Alt != "" {
					imported = res.Alt
				}
				// A listing knows the import ID.
				items := []selection.OwnedItem{{Node: selection.Node{Type: res.Type, IDs: []string{imported}}, Scope: cloud.scope}}
				entry := selection.Ignored{Provider: cloud.provider, Account: cloud.account, Type: res.Type}
				// As the list has it after this run, and after a run that
				// records it by its import ID.
				for _, ids := range [][2]string{{res.UID, res.Alt}, {imported, ""}} {
					entry.ID, entry.Alt = ids[0], ids[1]
					if !ignoreOf(t, out, entry).Of(items, nil)[0] {
						t.Errorf("%s: ignored as %q (alt %q), not left out", res.Type, entry.ID, entry.Alt)
					}
				}
				teams := &selection.Ownership{Ours: []string{"other"}, Teams: []selection.Team{
					{Name: "other"},
					{Name: "security", Match: []selection.Match{{Type: selection.Patterns{res.Type}, ID: selection.Patterns{imported}}}},
				}}
				if claim := teams.Claims(items, nil, nil)[0]; claim.Team != "security" {
					t.Errorf("%s: %q isn't the team's that names it: %+v", res.Type, imported, claim)
				}
			}
		}
		if seen != 2*len(types) {
			t.Errorf("%s: %d resources exported, want %d", name, seen, 2*len(types))
		}
	}
}

// ignoreOf is the ignore list of entry, loaded from a file in dir.
func ignoreOf(t *testing.T, dir string, entry selection.Ignored) *selection.IgnoreList {
	t.Helper()
	content, err := json.Marshal(map[string]any{"version": selection.IgnoreVersion, "resources": []selection.Ignored{entry}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ignore.json")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := selection.LoadIgnore(path)
	if err != nil {
		t.Fatal(err)
	}
	return list
}
