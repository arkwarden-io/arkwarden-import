// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package azure

import (
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
	"github.com/arkwarden-io/arkwarden-import/internal/providers/providertest"
)

const queryTagsSub = "00000000-0000-0000-0000-000000000001"

// queried is a resource of type typ the query service listed by identity,
// in resource group rg1 of queryTagsSub.
func queried(typ string, identity map[string]string) harvest.Resource {
	identity["subscription_id"] = queryTagsSub
	if _, ok := identity["resource_group_name"]; !ok {
		identity["resource_group_name"] = "rg1"
	}
	return harvest.RecordIdentity(identity, identity["name"], typ, "azurerm")
}

func graphRow(path, tags string) string {
	return `{"id":"/subscriptions/` + queryTagsSub + `/resourceGroups/RG1/providers/` + path + `","tags":` + tags + `}`
}

func queryTagsProvider(cloud *providertest.Cloud) *Provider {
	return &Provider{subscriptionID: queryTagsSub, credential: fakeCredential{}, clientOptions: fakeOptions(cloud)}
}

// What the query service listed takes its tags from one paged Resource
// Graph query, however many resources there are: none has a request of its
// own. Azure IDs match whatever their case, and a resource with no tags
// found is left out, which keeps its tags unread.
func TestTagsOfQueryResultsAskNothingPerResource(t *testing.T) {
	t.Parallel()
	cloud := providertest.New(providertest.Pages(
		`{"totalRecords":4,"count":2,"$skipToken":"more","data":[`+
			graphRow("Microsoft.Network/applicationSecurityGroups/Web", `{"env":"prod"}`)+`,`+
			graphRow("Microsoft.Network/applicationSecurityGroups/bare", `null`)+`]}`,
		`{"totalRecords":4,"count":2,"data":[`+
			graphRow("Microsoft.Network/virtualNetworks/net1/subnets/app", `{"env":"dev"}`)+`,`+
			// Another type of the same name.
			graphRow("Microsoft.Network/networkSecurityGroups/db", `{"env":"other"}`)+`]}`,
	))
	web := queried("azurerm_application_security_group", map[string]string{"name": "web"})
	subnet := queried("azurerm_subnet", map[string]string{"name": "app", "virtual_network_name": "NET1"})
	resources := []harvest.Resource{
		web,
		subnet,
		queried("azurerm_application_security_group", map[string]string{"name": "bare"}),
		queried("azurerm_application_security_group", map[string]string{"name": "db"}),
		queried("azurerm_application_security_group", map[string]string{"name": "web", "resource_group_name": "rg2"}),
		queried("azurerm_subnet", map[string]string{"name": "app", "virtual_network_name": "net2"}),
	}
	for i := range 50 {
		resources = append(resources, queried("azurerm_application_security_group", map[string]string{"name": fmt.Sprintf("none-%d", i)}))
	}

	tags, err := queryTagsProvider(cloud).Tags(t.Context(), resources)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]map[string]string{
		"azurerm_application_security_group " + web.Observed.ID: {"env": "prod"},
		"azurerm_subnet " + subnet.Observed.ID:                  {"env": "dev"},
	}
	if !reflect.DeepEqual(tags, want) {
		t.Errorf("tags %v, want %v", tags, want)
	}
	if got := len(cloud.Requests()); got != 2 {
		t.Errorf("%d requests for %d resources, want one a page", got, len(resources))
	}
}

// Where resource_graph listed the scope in the same call, its rows give the
// tags, with no request more.
func TestTagsOfQueryResultsReuseTheListing(t *testing.T) {
	t.Parallel()
	row := graphRow("Microsoft.Network/applicationSecurityGroups/web", `{"env":"prod"}`)
	cloud := providertest.New(func(r providertest.Request) providertest.Answer {
		switch {
		case !strings.HasSuffix(r.Path, "/providers/Microsoft.ResourceGraph/resources"):
			return providertest.JSON(`{"value":[]}`)
		case strings.Contains(r.Body, "resourcecontainers"):
			return providertest.JSON(`{"totalRecords":0,"count":0,"data":[]}`)
		}
		return providertest.JSON(`{"totalRecords":1,"count":1,"data":[` + row + `]}`)
	})
	p := queryTagsProvider(cloud)
	lister, err := p.Lister(resourceGraphService)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lister.List(t.Context(), harvest.Settings{}); err != nil {
		t.Fatal(err)
	}
	before := len(cloud.Requests())

	web := queried("azurerm_application_security_group", map[string]string{"name": "web"})
	tags, err := p.Tags(t.Context(), []harvest.Resource{web})
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]map[string]string{"azurerm_application_security_group " + web.Observed.ID: {"env": "prod"}}; !reflect.DeepEqual(tags, want) {
		t.Errorf("tags %v, want %v", tags, want)
	}
	if got := len(cloud.Requests()) - before; got != 0 {
		t.Errorf("%d requests more, want none", got)
	}
}

// Without query results there is nothing to read: the listers recorded the
// tags. A cloud without Resource Graph leaves them unread; any other
// failure is reported.
func TestTagsAsksResourceGraphOnlyForQueryResults(t *testing.T) {
	t.Parallel()
	web := queried("azurerm_application_security_group", map[string]string{"name": "web"})
	listed := harvest.Record("/subscriptions/x", "x", "azurerm_resource_group", "azurerm", nil)
	for _, tc := range []struct {
		name      string
		status    int
		resources []harvest.Resource
		requests  int
		fails     bool
	}{
		{"no query results", http.StatusForbidden, []harvest.Resource{listed}, 0, false},
		{"no Resource Graph", http.StatusNotFound, []harvest.Resource{web}, 1, false},
		{"refused", http.StatusForbidden, []harvest.Resource{web}, 1, true},
	} {
		cloud := providertest.New(func(r providertest.Request) providertest.Answer { return armError(tc.status, r.Path) })
		tags, err := queryTagsProvider(cloud).Tags(t.Context(), tc.resources)
		if (err != nil) != tc.fails || len(tags) != 0 || len(cloud.Requests()) != tc.requests {
			t.Errorf("%s: tags %v, error %v, %d requests", tc.name, tags, err, len(cloud.Requests()))
		}
	}
}
