// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package azure

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/magodo/azlist/azlist"
	"github.com/magodo/aztft/aztft"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
)

// ReachableTypes returns the azurerm types resource_graph can list, sorted:
// those the catalogue's inventory entries or aztft map a resource of some
// Resource Manager type to, for each type azlist's ARM schema has, as
// keptTypes decides which child types to keep. It reads no cloud and signs
// in to nothing. The types the provider leaves out (see missingTypes) are
// not among them.
func ReachableTypes(cat *catalogue.Catalogue) ([]string, error) {
	tree, err := azlist.BuildARMSchemaTree(azlist.ARMSchemaFile)
	if err != nil {
		return nil, fmt.Errorf("azlist's ARM schema: %w", err)
	}
	found := map[string]bool{}
	// Every type is a key of the tree, as well as a child of its parent.
	for armType := range tree {
		for _, typ := range cat.InventoryTypes(armType) {
			found[typ] = true
		}
		if strings.EqualFold(armType, workspaceTableType) {
			found[microsoftTableType] = true
			found[customLogTableType] = true
		}
		for _, id := range sampleIDs(armType) {
			mapped, _, err := aztft.QueryType(id, nil)
			if err != nil {
				continue
			}
			for _, t := range mapped {
				found[t.TFType] = true
			}
		}
	}
	for _, typ := range missingTypes {
		delete(found, typ)
	}
	return slices.Sorted(maps.Keys(found)), nil
}
