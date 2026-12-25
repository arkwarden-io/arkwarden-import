// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// inventoryDir is where discover saves what it listed, in the output
// directory (see importer.CheckpointDir and importer.inventoryPath).
var inventoryDir = filepath.Join(".arkwarden-import", "inventory")

// inventoryListFile is the file of the inventory directory that names the
// inventories the last discover run saved (importer.InventoryListFile, which
// a test checks it against).
const inventoryListFile = "discover.files"

// inventoryVersion is the format of the saved inventories this reads
// (importer.InventoryVersion, which a test checks it against).
const inventoryVersion = 2

// listed is what export reads of a saved inventory: a projection, not the
// inventory. It names the fields export may use. The attributes each
// record holds, which are as sensitive as state, are not among them, so
// the decoder skips them and no code here can reach them.
type listed struct {
	Version  int    `json:"version"`
	Provider string `json:"provider"`
	Scope    string `json:"scope"`
	// Failures are why the listing failed in part; only whether there were
	// any is used.
	Failures []string `json:"failures"`
	Records  []struct {
		Type string `json:"type"`
		ID   string `json:"id"`
		// Service is the service that listed it, which names the scope the
		// selection file keeps it in (see Options.ScopeOfService); "" in an
		// inventory saved before it was recorded.
		Service string `json:"service"`
		// ImportID is the ID the report, the findings and the selection
		// file know the resource by (importer.record), which for some
		// types isn't the ID the lister found; "" in an inventory
		// saved before it was recorded.
		ImportID string            `json:"import_id"`
		Name     string            `json:"name"`
		Tags     map[string]string `json:"tags"`
	} `json:"records"`
}

// listedResource is one record of a saved inventory, with the scope of the
// call that listed it.
type listedResource struct {
	Scope, Type, ID, Name string
	// Provider is the provider of the inventory it is in, and Service the
	// service that listed it (see Options.ScopeOfService).
	Provider, Service string
	Tags              map[string]string
	// Owner is what manages the resource, one of the report package's Owner
	// constants, as the selection file's reason for it says (see
	// selectionOwners); "" for a resource the inventories alone list.
	Owner string
	// Team and TeamHint are the selection file's.
	Team, TeamHint string
	// Ours says Team is one of ownership.ours.
	Ours bool
}

// readInventories reads the inventories discover saved in the output
// directory out, in the order of their file names. There may be none.
func readInventories(out string) ([]listedResource, error) {
	d, err := readDiscovery(out)
	if err != nil {
		return nil, err
	}
	return d.resources, nil
}

// discovery is what the inventories discover saved in an output directory
// say, with the bytes that name the run.
type discovery struct {
	resources []listedResource
	// files is how many inventories there are.
	files int
	// provider is the provider of the first inventory.
	provider string
	// scopes are the scopes of the inventories, which name an account even
	// where a listing found nothing in it.
	scopes []string
	// failed is whether any listing failed in part.
	failed bool
	// content is the inventories' bytes, in the order of their file names.
	content []byte
}

// inventoryFiles returns the saved inventories of the output directory out
// that an export reads, in the order of their file names: those the last
// discover run saved, which it listed in inventoryListFile. The directory
// keeps the inventories of earlier calls too, of other regions, profiles or
// roles, which another run's resources must not be mixed with. Without the
// list, as in a directory an earlier release wrote, it is every inventory
// there.
func inventoryFiles(out string) ([]string, error) {
	dir := filepath.Join(out, inventoryDir)
	list, err := os.ReadFile(filepath.Join(dir, inventoryListFile))
	if errors.Is(err, fs.ErrNotExist) {
		files, err := filepath.Glob(filepath.Join(dir, "*.json"))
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
		files = append(files, filepath.Join(dir, name))
	}
	sort.Strings(files)
	return files, nil
}

// readDiscovery reads the inventories the last discover run saved in the
// output directory out (see inventoryFiles), in the order of their file
// names. There may be none.
func readDiscovery(out string) (*discovery, error) {
	files, err := inventoryFiles(out)
	if err != nil {
		return nil, err
	}
	d := &discovery{files: len(files)}
	for _, file := range files {
		content, err := os.ReadFile(file)
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s names %s, which is not there: run discover again", inventoryListFile, filepath.Base(file))
		}
		if err != nil {
			return nil, err
		}
		var l listed
		if err := json.Unmarshal(content, &l); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(file), err)
		}
		if l.Version != inventoryVersion {
			return nil, fmt.Errorf("%s: inventory version %d, want %d: run discover again", filepath.Base(file), l.Version, inventoryVersion)
		}
		if d.provider == "" {
			d.provider = l.Provider
		}
		d.failed = d.failed || len(l.Failures) > 0
		d.scopes = append(d.scopes, l.Scope)
		d.content = append(d.content, content...)
		for _, rec := range l.Records {
			d.resources = append(d.resources, listedResource{Scope: l.Scope, Provider: l.Provider, Service: rec.Service, Type: rec.Type, ID: listedID(rec.ID, rec.ImportID), Name: rec.Name, Tags: rec.Tags})
		}
	}
	return d, nil
}

// listedID is the ID an export keys a saved record by: its import ID,
// which the report and the findings name the resource by (see entries),
// else, for an inventory saved without it, the ID its lister found.
func listedID(id, importID string) string {
	if importID != "" {
		return importID
	}
	return id
}
