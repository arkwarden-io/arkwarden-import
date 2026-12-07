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
// the entry in that scope, else one the file lists without a scope (files
// written before discover recorded scopes have none, as selection.File does
// for them); "" if the file has no entry or its entry has no reason.
func (o selectionOwners) ownerOf(scope, typ, id string) string {
	if owner, ok := o[entryKey{scope, typ, id}]; ok {
		return owner
	}
	return o[entryKey{"", typ, id}]
}

// stamp sets the owner of each listed resource from the selection file.
func (o selectionOwners) stamp(listed []listedResource) {
	for i, l := range listed {
		listed[i].Owner = o.ownerOf(l.Scope, l.Type, l.ID)
	}
}
