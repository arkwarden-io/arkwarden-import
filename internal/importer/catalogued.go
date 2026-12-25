// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/tftypes"
)

// cataloguedPreset is the value of --query-types that names the types of
// the provider's preset.
const cataloguedPreset = "@catalogued"

// cataloguedJSON holds the presets, by provider. listcoverage generates it
// from the providers' releases, and the adapters workflow checks that it is
// current (see internal/catalogue/cmd/listcoverage).
//
//go:embed catalogued_query_types.json
var cataloguedJSON []byte

var catalogued = mustParseCatalogued(cataloguedJSON)

type queryPreset struct {
	Version string   `json:"version"`
	Types   []string `json:"types"`
}

func mustParseCatalogued(data []byte) map[string]queryPreset {
	var presets map[string]queryPreset
	if err := json.Unmarshal(data, &presets); err != nil {
		panic(fmt.Errorf("catalogued query types: %w", err))
	}
	return presets
}

// expandQueryTypes replaces @catalogued among options.QueryTypes, where the
// query service runs, with the types of provider's preset that none of its
// services lists. Those the run didn't name too are optional: a release
// with no list resource for one, such as an older one a module pins, leaves
// it out instead of failing.
func expandQueryTypes(provider harvest.Provider, options *Options) error {
	if !usesQuery(*options) || !slices.Contains(options.QueryTypes, cataloguedPreset) {
		return nil
	}
	types := slices.DeleteFunc(slices.Clone(options.QueryTypes), func(t string) bool { return t == cataloguedPreset })
	listed := provider.Profile().ListedTypes
	optional := map[string]bool{}
	for _, typ := range catalogued[catalogueName(provider.Name())].Types {
		if listed[typ] == "" && listed[tftypes.Canonical(typ)] == "" && !slices.Contains(types, typ) {
			optional[typ] = true
			types = append(types, typ)
		}
	}
	if len(types) == 0 {
		return fmt.Errorf("--query-types: %s has no types for %s: name the types to list", cataloguedPreset, provider.Name())
	}
	options.QueryTypes, options.optionalQueryTypes = types, optional
	return nil
}
