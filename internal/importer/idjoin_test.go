// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// stateWith writes a Terraform state holding one instance of typ whose ID
// is id, and returns its path.
func stateWith(t *testing.T, typ, id string) string {
	t.Helper()
	content, err := json.Marshal(map[string]any{"version": 4, "resources": []any{map[string]any{
		"mode": "managed", "type": typ, "name": "x",
		"instances": []any{map[string]any{"attributes": map[string]string{"id": id}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "terraform.tfstate")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

// A resource whose import ID isn't its lister's ID is left out as managed
// whichever of the two a state names it by: Terraform writes some types'
// state with the ID the cloud gave (an ECS service's ARN) and imports
// others by one it builds (a Route 53 record's, a Lambda permission's).
func TestManagedStateFindsResourcesByEitherID(t *testing.T) {
	t.Parallel()
	for _, tc := range idMismatches {
		for form, state := range map[string]func(r harvest.Resource, importID string) string{
			"the lister ID": func(r harvest.Resource, _ string) string { return r.Observed.ID },
			"the import ID": func(_ harvest.Resource, importID string) string { return importID },
		} {
			t.Run(tc.typ+"/"+tc.id+"/"+form, func(t *testing.T) {
				t.Parallel()
				cat := catalogue.MustBuiltin(catalogueName(tc.provider))
				importID := importIDFunc(cat)
				r := harvest.Record(tc.id, "n", tc.typ, tc.provider, tc.attributes)
				id, _ := importID(r)
				listed := listing{resources: map[string][]harvest.Resource{"svc": {r}}}
				sources := sourcesOf(t, listed, nil)
				options := Options{ManagedState: []string{stateWith(t, tc.typ, state(r, id))}}
				if err := excludeManaged(t.Context(), NewRun(), options, listed.resources, sources, importID); err != nil {
					t.Fatal(err)
				}
				if sources.Reason(r) == "" {
					t.Errorf("%s %s with the state naming it by %s is not left out as managed", tc.typ, tc.id, form)
				}
			})
		}
	}
}

// An incremental import finds what a root holds, by import ID, in what the
// listing returned, whichever ID the lister gave it.
func TestListingFindsResourcesByImportID(t *testing.T) {
	t.Parallel()
	for _, tc := range idMismatches {
		t.Run(tc.typ+"/"+tc.id, func(t *testing.T) {
			t.Parallel()
			cat := catalogue.MustBuiltin(catalogueName(tc.provider))
			importID := importIDFunc(cat)
			r := harvest.Record(tc.id, "n", tc.typ, tc.provider, tc.attributes)
			listed := listing{resources: map[string][]harvest.Resource{"svc": {r}}}
			here, why := listedInScope(&fakeProvider{}, &callContext{cat: cat, services: []string{"svc"}, scope: "aws/123/eu-west-2", importID: importID}, "", listed, nil, nil)
			if here == nil {
				t.Fatal(why)
			}
			here.types[tc.typ] = true
			id, _ := importID(r)
			existing := map[engine.External]string{engine.ResourceKey(tc.typ, id): tc.typ + ".x"}
			if got := here.notInCloud(existing); len(got) != 0 {
				t.Errorf("%s %s, held by its import ID %q, is reported gone: %+v", tc.typ, tc.id, id, got)
			}
		})
	}
}
