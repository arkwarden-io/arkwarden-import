// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package azure

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"sync"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azcore/to"
	"github.com/Azure/azure-sdk-for-go/sdk/resourcemanager/resourcegraph/armresourcegraph"
	"github.com/magodo/armid"
	"github.com/magodo/azlist/azlist"
	"github.com/magodo/aztft/aztft"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/logging"
)

// graphTagRows are the tags of the rows Resource Graph returned to
// resource_graph in this call, for what the query service lists after it
// (see Provider.Tags). The zero value has read none.
type graphTagRows struct {
	mu   sync.Mutex
	rows []taggedRow
	read bool
}

// taggedRow is a resource's ID and tags.
type taggedRow struct {
	id   armid.ResourceId
	tags map[string]string
}

// record keeps the tags of listed, the rows of one listing.
func (g *graphTagRows) record(listed []azlist.AzureResource) {
	if g == nil {
		return
	}
	rows := make([]taggedRow, 0, len(listed))
	for _, res := range listed {
		rows = append(rows, taggedRow{res.Id, tagMap(res.Properties["tags"])})
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rows, g.read = rows, true
}

func (g *graphTagRows) recorded() ([]taggedRow, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.rows, g.read
}

// Tags returns the tags of what the query service listed: the listers record
// the tags of what they list, but Terraform's list resources return none.
// They come from the rows resource_graph read, else from one paged Resource
// Graph query of the scope, with no request per resource. A resource with no
// tags found is left out, which leaves them unread, as does a cloud without
// Resource Graph.
func (p *Provider) Tags(ctx context.Context, resources []harvest.Resource) (map[string]map[string]string, error) {
	queried := slices.DeleteFunc(slices.Clone(resources), func(r harvest.Resource) bool {
		return !harvest.ListedByIdentity(r) || r.Observed.Identity["name"] == ""
	})
	if len(queried) == 0 {
		return nil, nil
	}
	rows, read := p.graphTags.recorded()
	if !read {
		var err error
		if rows, err = p.queryTagRows(ctx); err != nil {
			var response *azcore.ResponseError
			if errors.As(err, &response) && response.StatusCode == http.StatusNotFound {
				logging.Warnf("azurerm: no Resource Graph to read the tags of the %d resources Terraform listed from: they stay unread", len(queried))
				return nil, nil
			}
			return nil, err
		}
	}
	byName := map[string][]taggedRow{}
	for _, row := range rows {
		name := strings.ToLower(lastSegment(row.id.String()))
		byName[name] = append(byName[name], row)
	}
	cat := p.catalogue
	if cat == nil {
		cat = catalogue.MustBuiltin("azurerm")
	}
	tags := map[string]map[string]string{}
	for _, r := range queried {
		var found []taggedRow
		for _, row := range byName[strings.ToLower(r.Observed.Identity["name"])] {
			if identifies(r.Observed.Identity, row.id) && slices.Contains(azurermTypes(cat, row.id), r.Address.Type) {
				found = append(found, row)
			}
		}
		// Two resources say neither which one is meant.
		if len(found) == 1 && len(found[0].tags) > 0 {
			tags[r.Address.Type+" "+r.Observed.ID] = found[0].tags
		}
	}
	return tags, nil
}

// queryTagRows reads the tags of everything in the scope from Resource Graph.
func (p *Provider) queryTagRows(ctx context.Context) ([]taggedRow, error) {
	predicate, err := graphPredicate(p.subscriptionID, p.resourceGroup)
	if err != nil {
		return nil, err
	}
	properties, err := graphQuery(ctx, p.credential, p.clientOptions, armresourcegraph.QueryRequest{
		Query:         to.Ptr("resources | where " + predicate + " | project id, tags | order by id asc"),
		Subscriptions: []*string{to.Ptr(p.subscriptionID)},
	})
	if err != nil {
		return nil, err
	}
	rows := make([]taggedRow, 0, len(properties))
	for _, row := range properties {
		s, _ := row["id"].(string)
		if id, err := armid.ParseResourceId(s); err == nil {
			rows = append(rows, taggedRow{id, tagMap(row["tags"])})
		}
	}
	return rows, nil
}

// identifies reports whether identity, a list resource's, names the resource
// with id: the same subscription and resource group, and its other values
// are the names of the resource and its parents. Azure keeps no one case of
// an ID, so they match whatever their case.
func identifies(identity map[string]string, id armid.ResourceId) bool {
	group, subscription := "", ""
	var names []string
	for scope := id; scope != nil; scope = scope.ParentScope() {
		switch s := scope.(type) {
		case *armid.ResourceGroup:
			group, subscription = s.Name, s.SubscriptionId
		case *armid.SubscriptionId:
			subscription = s.Id
		case *armid.ScopedResourceId:
			names = append(names, s.Names()...)
		}
	}
	var want []string
	for k, v := range identity {
		if k != "subscription_id" && k != "resource_group_name" {
			want = append(want, strings.ToLower(v))
		}
	}
	for i := range names {
		names[i] = strings.ToLower(names[i])
	}
	slices.Sort(names)
	slices.Sort(want)
	return strings.EqualFold(identity["subscription_id"], subscription) &&
		strings.EqualFold(identity["resource_group_name"], group) && slices.Equal(names, want)
}

// azurermTypes are the types resource_graph could map id to, as far as the
// ID says (see graphResources).
func azurermTypes(cat *catalogue.Catalogue, id armid.ResourceId) []string {
	if types := cat.FromInventory(id.TypeString(), id.String()); len(types) > 0 {
		return types
	}
	found, _, err := aztft.QueryType(id.String(), nil)
	if err != nil {
		return nil
	}
	types := make([]string, len(found))
	for i, t := range found {
		types[i] = t.TFType
	}
	return types
}
