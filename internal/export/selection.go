// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package export

import (
	"fmt"

	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// selectionOwners says what manages each resource a selection file lists,
// as the reason it gives for leaving the resource out says (see
// report.OwnerOf). Discover writes the reason and the saved inventories
// hold none, so a discover run's export joins the two by scope, type and ID.
// Only the reasons are read: no tag, name or other field of an entry is
// used.
type selectionOwners map[entryKey]string

// readSelectionOwners reads the selection file at path and returns the
// manager of every entry, "" for one the default rules include. A resource
// the file doesn't list is not in the result.
func readSelectionOwners(path string) (selectionOwners, error) {
	f, err := selection.Load(path)
	if err != nil {
		return nil, fmt.Errorf("selection file: %w", err)
	}
	owners := make(selectionOwners, len(f.Resources))
	for _, r := range f.Resources {
		owners[entryKey{r.Scope, r.Type, r.ID}] = report.OwnerOf(r.Reason)
	}
	return owners, nil
}

// ownerOf returns what manages the resource of typ with id listed in scope:
// the entry in that scope, else, if the resource is the only one of that type
// and ID the inventories list, one the file lists without a scope (files
// written before discover recorded scopes have none, as selection.File does
// for them); "" if the file has no entry or its entry has no reason. An entry
// without a scope can't tell two accounts' resources of one ID apart, so it
// is never taken for the one of another scope when the ID is listed in more
// than one: a resource nothing is known to manage is not told managed.
func (o selectionOwners) ownerOf(scope, typ, id string, listedIn int) string {
	if owner, ok := o[entryKey{scope, typ, id}]; ok {
		return owner
	}
	if listedIn > 1 {
		return ""
	}
	return o[entryKey{"", typ, id}]
}

// stamp sets the owner of each listed resource from the selection file.
// Discover keeps a service's resources in the scope the provider names for
// them (scopeOf, see Options.ScopeOfService), which isn't always the scope
// of the call that listed them: AWS's global services are listed in the
// profile's region without --regions and kept in the global scope. So a
// resource joins the file by that scope, not the inventory's. scopeOf may be
// nil: the inventory's scope is then the file's.
func (o selectionOwners) stamp(listed []listedResource, scopeOf func(provider, service, scope string) string) {
	type idKey struct{ typ, id string }
	scopes := make([]string, len(listed))
	in := map[idKey]map[string]bool{}
	for i, l := range listed {
		scopes[i] = l.Scope
		if scopeOf != nil && l.Scope != "" && l.Service != "" {
			scopes[i] = scopeOf(l.Provider, l.Service, l.Scope)
		}
		k := idKey{l.Type, l.ID}
		if in[k] == nil {
			in[k] = map[string]bool{}
		}
		in[k][scopes[i]] = true
	}
	for i, l := range listed {
		listed[i].Owner = o.ownerOf(scopes[i], l.Type, l.ID, len(in[idKey{l.Type, l.ID}]))
	}
}
