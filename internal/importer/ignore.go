// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/engine"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
	"github.com/arkwarden-io/arkwarden-import/pkg/secretscan"
)

// loadIgnore reads the ignore list of --ignore once per run. The inventory
// it was made from may have hashed IDs, with the key of
// ARKWARDEN_IMPORT_EXPORT_KEY, so that key matches them too.
func (r *Run) loadIgnore(path string) error {
	if path == "" || r.ignore != nil {
		return nil
	}
	list, err := selection.LoadIgnore(path)
	if err != nil {
		return fmt.Errorf("--ignore: %w", err)
	}
	if key := strings.TrimSpace(os.Getenv(secretscan.KeyEnv)); len(key) >= secretscan.MinKeyLength {
		list.HashKey = []byte(key)
	}
	r.ignore = list
	return nil
}

// dropIgnored removes from f the entries the ignore list leaves out, as far
// as the file alone says.
func (r *Run) dropIgnored(f *selection.File, foldCase []string) {
	if r.ignore == nil {
		return
	}
	items := make([]selection.OwnedItem, len(f.Resources))
	for i, e := range f.Resources {
		items[i] = selection.OwnedItem{Node: selection.Node{Type: e.Type, IDs: []string{e.ID}}, Scope: e.Scope}
	}
	ignored := r.ignore.Of(items, foldCase)
	kept := f.Resources[:0]
	for i, e := range f.Resources {
		if !ignored[i] {
			kept = append(kept, e)
		}
	}
	f.Resources = kept
}

// heldByRoots returns a func that says which root of --out has a resource,
// "" for none.
func (r *Run) heldByRoots(options Options) (func(typ, id string) string, error) {
	var held map[engine.External]string
	if options.Out != "" {
		var err error
		if held, _, err = r.outputIndex(options.Out).generatedResources(); err != nil {
			return nil, err
		}
	}
	return func(typ, id string) string {
		if dir, ok := held[engine.ResourceKey(typ, id)]; ok {
			return relativePath(options.Out, dir)
		}
		return ""
	}, nil
}

// warnKept warns that the ignore list doesn't take a resource out of where
// Terraform has it.
func (r *Run) warnKept(typ, id, where string) {
	w := fmt.Sprintf("%s %s is on the ignore list, but %s has it: it stays there; to stop managing it, take it out of the code in a pull request", typ, id, where)
	if r.report.AddWarning(w) {
		logging.Warnf("%s", w)
	}
}

// ignoreInCall has the default selection of an Import call leave out what
// the ignore list, or an entry an earlier one left out, names, but what a
// root or its state already has.
func (r *Run) ignoreInCall(c *callContext, l *callListing, chosen *selection.File) error {
	var items []selection.OwnedItem
	var resources []harvest.Resource
	var entryIgnored []bool
	for _, service := range slices.Sorted(maps.Keys(l.listed.resources)) {
		scope := l.listed.selectionScope(service, c.scope)
		for _, res := range l.listed.resources[service] {
			if id, ok := c.importID(res); ok {
				items = append(items, ownedItem(res, id, scope, l.listed.tagsOf(res)))
				resources = append(resources, res)
				entryIgnored = append(entryIgnored, chosen != nil && chosen.EntryIgnored(scope, res.Address.Type, id))
			}
		}
	}
	if r.ignore == nil && !slices.Contains(entryIgnored, true) {
		return nil
	}
	named := make([]bool, len(items))
	if r.ignore != nil {
		named = r.ignore.Of(items, l.foldCase)
	}
	var held func(typ, id string) string
	var ignored, kept []harvest.Resource
	for i, res := range resources {
		if !named[i] && !entryIgnored[i] {
			continue
		}
		if held == nil {
			var err error
			if held, err = r.heldByRoots(c.options); err != nil {
				return err
			}
		}
		typ, id := res.Address.Type, items[i].IDs[0]
		where := held(typ, id)
		if where == "" {
			where = l.stated[typ+" "+id]
		}
		if where != "" {
			kept = append(kept, res)
			if named[i] {
				r.warnKept(typ, id, where)
			}
		}
		if named[i] {
			ignored = append(ignored, res)
		}
	}
	// A run gated on policy findings judges the entries that include a
	// resource, so it restores none.
	l.defaults.Ignore(ignored, kept, r.ignore != nil && !c.options.gated())
	return nil
}

// ignoreChildren leaves out the children of the selected resources (see
// withChildImports) that the ignore list names, but those a root has.
func (r *Run) ignoreChildren(c *callContext, l *callListing, byService map[string][]harvest.Resource) error {
	if r.ignore == nil {
		return nil
	}
	selected := map[string]bool{}
	for _, resources := range l.selected {
		for _, res := range resources {
			selected[res.Address.Type+" "+res.Observed.ID] = true
		}
	}
	var held func(typ, id string) string
	for service, resources := range byService {
		scope := l.listed.selectionScope(service, c.scope)
		var out []harvest.Resource
		for _, res := range resources {
			id, ok := c.importID(res)
			typ := res.Address.Type
			if !ok || selected[typ+" "+res.Observed.ID] || !r.ignore.Of([]selection.OwnedItem{ownedItem(res, id, scope, nil)}, l.foldCase)[0] {
				out = append(out, res)
				continue
			}
			if held == nil {
				var err error
				if held, err = r.heldByRoots(c.options); err != nil {
					return err
				}
			}
			if where := held(typ, id); where != "" {
				r.warnKept(typ, id, where)
				out = append(out, res)
				continue
			}
			r.discovered[typ]++
			r.report.Exclude(c.scope, typ, id, report.Decided(report.ReasonIgnored))
		}
		byService[service] = out
	}
	return nil
}

// ignoreListed writes on what discover lists that the ignore list leaves it
// out, unless another state or tool manages it. It is called once the run
// listed everything, after claimListed and scopeToApp.
func (r *Run) ignoreListed() {
	if r.ignore == nil {
		return
	}
	for i, ignored := range r.ignore.Of(r.owned, r.ownedFoldCase) {
		if !ignored {
			continue
		}
		l := &r.listed[r.ownedAt[i]]
		switch report.OwnerOf(l.Reason) {
		case report.OwnerTerraformState, report.OwnerTerraformTag, report.OwnerCloudFormation, report.OwnerOtherTool:
			continue
		}
		l.Include, l.Reason, l.Ours = false, report.ReasonIgnored, false
	}
}
