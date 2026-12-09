// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package estate

import (
	"slices"
	"strings"
)

// tagsFailure starts the failure of a listing whose tags couldn't be read
// (importer's tagsFailure). It leaves no resource out, so it says nothing of
// whether the listing was whole.
const tagsFailure = "tags:"

// contribution is a saved inventory, with what its provider can list, as it
// bears on one scope.
type contribution struct {
	inv  InventoryListing
	info *ProviderInfo
}

// scopeOf returns the scope the selection file keeps the service's
// resources in, for a call that listed in scope.
func (c contribution) scopeOf(service string) string {
	if c.info == nil || c.info.ScopeOf == nil {
		return c.inv.Scope
	}
	return c.info.ScopeOf(service, c.inv.Scope)
}

// narrowed says the listing was narrowed, by a filter or by the provider's
// own settings: it left out resources of the services it ran.
func (c contribution) narrowed() bool {
	return c.inv.Filtered || len(c.inv.Narrowed) > 0
}

// failures returns the services the inventory's failures name, and whether
// one names none, so that any service may have failed.
func (c contribution) failures() (services []string, unnamed bool) {
	for _, f := range c.inv.Failures {
		if strings.HasPrefix(f, tagsFailure) {
			continue
		}
		name, ok := strings.CutPrefix(f, "service ")
		if ok {
			if name, _, ok = strings.Cut(name, ":"); ok {
				services = append(services, name)
				continue
			}
		}
		unnamed = true
	}
	return services, unnamed
}

// listedInFull says whether the inventory listed everything of service in
// scope: it ran, not narrowed, and neither it nor any failure that names
// none says otherwise.
func (c contribution) listedInFull(service string) bool {
	failed, unnamed := c.failures()
	return !c.narrowed() && !unnamed && slices.Contains(c.inv.Services, service) && !slices.Contains(failed, service)
}

// complete says whether the inventory listed in scope every service the
// provider lists by default, in full. Without the provider it can't say.
func (c contribution) complete(scope string) bool {
	if c.info == nil {
		return false
	}
	for _, service := range c.info.Services {
		if c.scopeOf(service) == scope && !c.listedInFull(service) {
			return false
		}
	}
	return true
}

// listings are the saved inventories of a discover run, by the scope each
// bears on.
type listings map[string][]contribution

// listingsOf says which scopes the saved inventories bear on. A call lists
// in the scope it ran in, and the services whose resources the provider
// keeps in another scope (see ProviderInfo.ScopeOf) in that one, so a
// call bears on every scope its services, or the ones it would list by
// default, map to.
func listingsOf(inventories []InventoryListing, provider func(name string) *ProviderInfo) listings {
	l := listings{}
	for _, inv := range inventories {
		var info *ProviderInfo
		if provider != nil {
			info = provider(inv.Provider)
		}
		c := contribution{inv: inv, info: info}
		scopes := []string{inv.Scope}
		if info != nil {
			for _, service := range append(slices.Clone(inv.Services), info.Services...) {
				if scope := c.scopeOf(service); !slices.Contains(scopes, scope) {
					scopes = append(scopes, scope)
				}
			}
		}
		for _, scope := range scopes {
			l[scope] = append(l[scope], c)
		}
	}
	return l
}

// of says how whole the listing of scope was: complete if an inventory
// shows no filter, no narrowing, no failure and every default service; partial if the
// inventories show what was left out; unknown if there is none, or the
// provider can't read it.
func (l listings) of(scope string) Listing {
	cs := l[scope]
	if len(cs) == 0 {
		return Listing{Status: ListingUnknown}
	}
	status := ListingPartial
	for _, c := range cs {
		failed, unnamed := c.failures()
		switch {
		case c.complete(scope):
			status = ListingComplete
		case c.info == nil && !c.narrowed() && len(failed) == 0 && !unnamed && status != ListingComplete:
			status = ListingUnknown
		}
		if status == ListingComplete {
			break
		}
	}
	if status == ListingUnknown {
		return Listing{Status: status}
	}
	var info *ProviderInfo
	for _, c := range cs {
		if c.info != nil {
			info = c.info
			break
		}
	}
	if info == nil {
		return Listing{Status: status}
	}
	n := 0
	for _, typ := range info.Types {
		service, listed := info.ServiceOf[typ]
		if !listed {
			n++
			continue
		}
		relevant, full := false, false
		for _, c := range cs {
			if c.scopeOf(service) != scope {
				continue
			}
			relevant = true
			full = full || c.listedInFull(service)
		}
		if relevant && !full {
			n++
		}
	}
	return Listing{Status: status, UnlistedTypes: &n}
}
