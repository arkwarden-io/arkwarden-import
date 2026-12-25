// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package importer

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/report"
	"github.com/arkwarden-io/arkwarden-import/internal/selection"
)

// ownedItem is a listed resource as the ownership section sees it.
func ownedItem(res harvest.Resource, id, scope string, tags map[string]string) selection.OwnedItem {
	item := selection.OwnedItem{Node: selection.NodeOf(res, id), Scope: scope, Name: res.RawName, Tags: tags, TagsUnread: harvest.TagsUnread(res, tags)}
	if res.Observed != nil {
		item.Attributes = res.Observed.Attributes
	}
	return item
}

// claimsOf returns what the ownership section says of what an import's call
// listed, by "<type> <import ID>"; empty without the section.
func (r *Run) claimsOf(listed listing, scope string, importID func(harvest.Resource) (string, bool), foldCase []string) map[string]*selection.Claim {
	if r.ownership == nil {
		return nil
	}
	var items []selection.OwnedItem
	var keys []string
	// In a stable order: listed is a map.
	for _, service := range slices.Sorted(maps.Keys(listed.resources)) {
		for _, res := range listed.resources[service] {
			if id, ok := importID(res); ok {
				items = append(items, ownedItem(res, id, listed.selectionScope(service, scope), listed.tagsOf(res)))
				keys = append(keys, res.Address.Type+" "+id)
			}
		}
	}
	claims := r.ownership.Claims(items, r.options.OwnerKeys, foldCase)
	byKey := make(map[string]*selection.Claim, len(claims))
	for i := range claims {
		byKey[keys[i]] = &claims[i]
	}
	return byKey
}

// addOwned keeps what a discover's call listed for claimListed: the
// entries of r.listed from first on are its resources.
func (r *Run) addOwned(listed listing, first int, importID func(harvest.Resource) (string, bool), foldCase []string) {
	if r.ownership == nil && r.ignore == nil {
		return
	}
	byKey := map[string]harvest.Resource{}
	for service, resources := range listed.resources {
		for _, res := range resources {
			if id, ok := importID(res); ok {
				byKey[service+"\n"+res.Address.Type+" "+id] = res
			}
		}
	}
	for i := first; i < len(r.listed); i++ {
		l := r.listed[i]
		res, ok := byKey[l.Service+"\n"+l.Type+" "+l.ID]
		if !ok {
			continue
		}
		r.owned = append(r.owned, ownedItem(res, l.ID, l.Scope, l.Tags))
		r.ownedAt = append(r.ownedAt, i)
	}
	for _, p := range foldCase {
		if !slices.Contains(r.ownedFoldCase, p) {
			r.ownedFoldCase = append(r.ownedFoldCase, p)
		}
	}
}

// claimListed decides by the ownership section what discover lists into the
// selection file, over what every call of the run listed, as a part and the
// resource it belongs to may be in two calls' scopes. What the default
// selection leaves out stays as it is. It is called once the run listed
// everything, before scopeToApp.
func (r *Run) claimListed() {
	if r.ownership == nil {
		return
	}
	claims := r.ownership.Claims(r.owned, r.options.OwnerKeys, r.ownedFoldCase)
	for i, at := range r.ownedAt {
		l := &r.listed[at]
		c := claims[i]
		l.Orphan = c.Orphan
		if l.Reason != "" && report.OwnerOf(l.Reason) != report.OwnerTeam && report.OwnerOf(l.Reason) != report.OwnerUnclear {
			continue
		}
		l.Include, l.Reason, l.Team, l.TeamHint = c.Include, c.Reason, c.Team, c.Hint
		l.Ours = c.Include && c.Team != "" && c.Reason == ""
	}
}

// teamLines are the log lines of what discover listed by team: how many
// each has, and how many need an owner decision.
func (r *Run) teamLines(d *report.Discovery, path string) []string {
	if r.ownership == nil {
		return nil
	}
	var parts []string
	for _, t := range d.Teams {
		name := t.Team
		switch contact := r.ownership.Contact(t.Team); {
		case slices.Contains(r.ownership.Ours, t.Team):
			name += " (ours)"
		case contact != "":
			name += " (" + contact + ")"
		}
		parts = append(parts, fmt.Sprintf("%s %d", name, t.Listed))
	}
	var lines []string
	if len(parts) > 0 {
		lines = append(lines, "by team: "+strings.Join(parts, ", "))
	}
	if d.OwnerUnclear > 0 {
		lines = append(lines, fmt.Sprintf("%d resources need an owner decision: see the entries of %s whose reason starts %q (arkwarden-import pick groups them)", d.OwnerUnclear, path, strings.TrimSpace(report.UnclearPrefix)))
	}
	return lines
}
