// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package estate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/nomenclature"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// inventoryDir is where discover saves what it listed, in the output
// directory (importer.CheckpointDir and importer.inventoryPath), and
// inventoryListFile the file in it that names the inventories of the last
// discover run (importer.InventoryListFile). A test checks both against the
// importer's.
var inventoryDir = filepath.Join(".arkwarden-import", "inventory")

const inventoryListFile = "discover.files"

// inventoryVersion is the format of the saved inventories this reads
// (importer.InventoryVersion, which a test checks it against).
const inventoryVersion = 2

// Input is what a ranking is made from.
type Input struct {
	// Entries are the resources of the selection file. Only what decides
	// who manages one is read: its scope, type, ID, name, whether it is
	// included, and the reason it isn't. Tags aren't used.
	Entries []selection.Resource
	// Listings say how each saved inventory listed; none when discover
	// saved none, or the ranking is of a selection file alone.
	Listings []InventoryListing
	// Naming is the selection file's naming convention, which a selection
	// file of the ranking keeps so an import from it is judged the same way.
	Naming *nomenclature.Policy
}

// InventoryListing is how one provider call of a discover run listed. It
// holds nothing of the resources: the saved inventories' records, and the
// attributes they hold, which are as sensitive as state, are never read.
type InventoryListing struct {
	// Provider is the provider's name, such as aws or azurerm.
	Provider string
	// Scope is where the call listed: provider, account and region.
	Scope string
	// Services are the services it ran.
	Services []string
	// Filtered is whether --id, --tag or --where narrowed it.
	Filtered bool
	// Narrowed is what the provider's own settings left out, as flags, such
	// as --resource-group=rg1 or --resource-explorer: none in an inventory an
	// earlier release saved, which reads as not narrowed.
	Narrowed []string
	// Failures are why it failed in part, as the inventory says; they are
	// read for the service they name and never shown.
	Failures []string
}

// savedInventory is what is read of a saved inventory: a projection, not
// the inventory. Its records, with their attributes, are not among the
// fields, so the decoder skips them and no code here can reach them.
type savedInventory struct {
	Version  int      `json:"version"`
	Provider string   `json:"provider"`
	Scope    string   `json:"scope"`
	Services []string `json:"services"`
	Filter   []string `json:"filter"`
	Narrowed []string `json:"narrowed"`
	Failures []string `json:"failures"`
}

// Load reads the selection file at path and, from the inventories the
// discover run saved in its output directory dir, how it listed. A directory
// with none, or "" for dir, gives a selection-only input; an inventory this
// release can't read is an error, as export's is.
func Load(path, dir string) (*Input, error) {
	f, err := selection.Load(path)
	if err != nil {
		return nil, fmt.Errorf("selection file: %w", err)
	}
	in := &Input{Entries: f.Resources, Naming: f.Naming}
	if dir == "" {
		return in, nil
	}
	files, err := inventoryFiles(dir)
	if err != nil {
		return nil, err
	}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s names %s, which is not there: run discover again", inventoryListFile, filepath.Base(file))
		}
		if err != nil {
			return nil, err
		}
		var inv savedInventory
		if err := json.Unmarshal(content, &inv); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
		if inv.Version != inventoryVersion {
			return nil, fmt.Errorf("%s: inventory version %d, want %d: run discover again", filepath.Base(file), inv.Version, inventoryVersion)
		}
		in.Listings = append(in.Listings, InventoryListing{
			Provider: inv.Provider, Scope: inv.Scope, Services: inv.Services, Filtered: len(inv.Filter) > 0, Narrowed: inv.Narrowed, Failures: inv.Failures,
		})
	}
	return in, nil
}

// inventoryFiles returns the saved inventories of the output directory dir
// the last discover run saved (the ones inventoryListFile names; every
// inventory there, in a directory an earlier release wrote), in the order of
// their file names. There may be none.
func inventoryFiles(dir string) ([]string, error) {
	inventories := filepath.Join(dir, inventoryDir)
	list, err := os.ReadFile(filepath.Join(inventories, inventoryListFile))
	if errors.Is(err, fs.ErrNotExist) {
		files, err := filepath.Glob(filepath.Join(inventories, "*.json"))
		if err != nil {
			return nil, err
		}
		sort.Strings(files)
		return files, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	for name := range strings.FieldsSeq(string(list)) {
		// A name, not a path: nothing is read outside the directory.
		if name != filepath.Base(name) || !strings.HasSuffix(name, ".json") {
			return nil, fmt.Errorf("%s: %q is not the name of an inventory: run discover again", inventoryListFile, name)
		}
		files = append(files, filepath.Join(inventories, name))
	}
	sort.Strings(files)
	return files, nil
}

// maxKnownScopes is how many scopes an error that lists them names.
const maxKnownScopes = 20

// CheckScopes returns an error if a pattern of Options.Scopes matches no
// scope of the selection file, naming the scopes it has, so that a typo is
// not read as an estate with nothing in it.
func CheckScopes(in *Input, patterns []string) error {
	known := map[string]bool{}
	for _, e := range in.Entries {
		known[e.Scope] = true
	}
	for _, pattern := range patterns {
		matcher := selection.Patterns{pattern}
		matched := false
		for scope := range known {
			if matcher.Matches(scope) {
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		if len(known) == 0 {
			return fmt.Errorf("--scope %q matches no scope: the selection file lists no resources", pattern)
		}
		names := make([]string, 0, len(known))
		for scope := range known {
			names = append(names, scopeText(scope))
		}
		sort.Strings(names)
		more := ""
		if len(names) > maxKnownScopes {
			more = fmt.Sprintf(" and %d more", len(names)-maxKnownScopes)
			names = names[:maxKnownScopes]
		}
		return fmt.Errorf("--scope %q matches no scope: the selection file has %s%s", pattern, strings.Join(names, ", "), more)
	}
	return nil
}
