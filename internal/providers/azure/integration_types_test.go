// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package azure

import (
	"strings"
	"testing"

	"github.com/magodo/azlist/azlist"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/providers/providertest"
)

// props wraps what a listing returns under properties, as Resource
// Manager does.
func props(p map[string]interface{}) map[string]interface{} {
	return map[string]interface{}{"properties": p}
}

// The integration and operations types (wave W3) get their azurerm type,
// and the ID they are imported by, from the listing alone: the types
// aztft can't tell from an ID, such as Front Door Standard and Premium
// against Classic, or a rule set of either, are read from what Resource
// Graph and azlist returned, so that mapping them sends no request to
// Resource Manager.
func TestIntegrationTypesMapFromTheListing(t *testing.T) {
	t.Parallel()
	g := matrixGroup + "/providers/"
	apim := g + "Microsoft.ApiManagement/service/gateway"
	cdn := g + "Microsoft.Cdn/profiles/edge"
	for _, tc := range []struct {
		name       string
		id         string
		properties map[string]interface{}
		wantType   string
		wantID     string // the import ID, when it isn't the resource's
	}{
		{"service bus namespace", g + "Microsoft.ServiceBus/namespaces/bus", nil, "azurerm_servicebus_namespace", ""},
		{"service bus topic", g + "Microsoft.ServiceBus/namespaces/bus/topics/orders", nil, "azurerm_servicebus_topic", ""},
		{"service bus topic subscription", g + "Microsoft.ServiceBus/namespaces/bus/topics/orders/subscriptions/billing", nil, "azurerm_servicebus_subscription", ""},
		{"service bus subscription rule", g + "Microsoft.ServiceBus/namespaces/bus/topics/orders/subscriptions/billing/rules/eu", nil, "azurerm_servicebus_subscription_rule", ""},
		{"service bus topic rule", g + "Microsoft.ServiceBus/namespaces/bus/topics/orders/authorizationRules/send", nil, "azurerm_servicebus_topic_authorization_rule", ""},
		{"service bus queue rule", g + "Microsoft.ServiceBus/namespaces/bus/queues/jobs/authorizationRules/listen", nil, "azurerm_servicebus_queue_authorization_rule", ""},
		{"event grid topic", g + "Microsoft.EventGrid/topics/events", nil, "azurerm_eventgrid_topic", ""},
		{"event grid domain", g + "Microsoft.EventGrid/domains/tenants", nil, "azurerm_eventgrid_domain", ""},
		{"event grid domain topic", g + "Microsoft.EventGrid/domains/tenants/topics/acme", nil, "azurerm_eventgrid_domain_topic", ""},
		{"event grid system topic", g + "Microsoft.EventGrid/systemTopics/storage", nil, "azurerm_eventgrid_system_topic", ""},
		{"event grid system topic subscription", g + "Microsoft.EventGrid/systemTopics/storage/eventSubscriptions/blobs", nil, "azurerm_eventgrid_system_topic_event_subscription", ""},
		{"event grid namespace", g + "Microsoft.EventGrid/namespaces/mqtt", nil, "azurerm_eventgrid_namespace", ""},
		{"event hubs namespace", g + "Microsoft.EventHub/namespaces/hubs", nil, "azurerm_eventhub_namespace", ""},
		{"event hub", g + "Microsoft.EventHub/namespaces/hubs/eventhubs/clicks", nil, "azurerm_eventhub", ""},
		{"event hub rule", g + "Microsoft.EventHub/namespaces/hubs/eventhubs/clicks/authorizationRules/send", nil, "azurerm_eventhub_authorization_rule", ""},
		{"event hubs cluster", g + "Microsoft.EventHub/clusters/dedicated", nil, "azurerm_eventhub_cluster", ""},
		{"api management service", apim, nil, "azurerm_api_management", ""},
		{"api management api", apim + "/apis/orders", props(map[string]interface{}{"apiRevision": "1", "isCurrent": true}), "azurerm_api_management_api", apim + "/apis/orders;rev=1"},
		{"api management api revision", apim + "/apis/orders;rev=2", props(map[string]interface{}{"apiRevision": "2", "isCurrent": false}), "azurerm_api_management_api", apim + "/apis/orders;rev=2"},
		{"api management api policy", apim + "/apis/orders/policies/policy", nil, "azurerm_api_management_api_policy", apim + "/apis/orders"},
		{"api management api operation", apim + "/apis/orders/operations/get", nil, "azurerm_api_management_api_operation", ""},
		{"api management product", apim + "/products/gold", nil, "azurerm_api_management_product", ""},
		{"api management group", apim + "/groups/partners", nil, "azurerm_api_management_group", ""},
		{"api management named value", apim + "/namedValues/region", nil, "azurerm_api_management_named_value", ""},
		{"api management backend", apim + "/backends/orders", nil, "azurerm_api_management_backend", ""},
		{"api management logger", apim + "/loggers/insights", nil, "azurerm_api_management_logger", ""},
		{"api management identity provider", apim + "/identityProviders/aad", props(map[string]interface{}{"type": "aad"}), "azurerm_api_management_identity_provider_aad", ""},
		{"front door profile", cdn, map[string]interface{}{"kind": "frontdoor", "sku": map[string]interface{}{"name": "Premium_AzureFrontDoor"}}, "azurerm_cdn_frontdoor_profile", ""},
		{"cdn profile", g + "Microsoft.Cdn/profiles/classic", map[string]interface{}{"kind": "cdn", "sku": map[string]interface{}{"name": "Standard_Microsoft"}}, "azurerm_cdn_profile", ""},
		{"front door endpoint", cdn + "/afdEndpoints/site", nil, "azurerm_cdn_frontdoor_endpoint", ""},
		{"front door origin group", cdn + "/originGroups/web", nil, "azurerm_cdn_frontdoor_origin_group", ""},
		{"front door origin", cdn + "/originGroups/web/origins/primary", nil, "azurerm_cdn_frontdoor_origin", ""},
		{"front door route", cdn + "/afdEndpoints/site/routes/default", nil, "azurerm_cdn_frontdoor_route", ""},
		{"front door rule set", cdn + "/ruleSets/headers", props(map[string]interface{}{"provisioningState": "Succeeded", "deploymentStatus": "NotStarted"}), "azurerm_cdn_frontdoor_rule_set", ""},
		{"front door rule", cdn + "/ruleSets/headers/rules/hsts", props(map[string]interface{}{"order": 1}), "azurerm_cdn_frontdoor_rule", ""},
		{"front door custom domain", cdn + "/customDomains/www", nil, "azurerm_cdn_frontdoor_custom_domain", ""},
		{"front door security policy", cdn + "/securityPolicies/waf", nil, "azurerm_cdn_frontdoor_security_policy", ""},
		{"front door web application firewall policy", g + "Microsoft.Network/frontDoorWebApplicationFirewallPolicies/standard", map[string]interface{}{"sku": map[string]interface{}{"name": "Premium_AzureFrontDoor"}}, "azurerm_cdn_frontdoor_firewall_policy", ""},
		{"classic front door", g + "Microsoft.Network/frontDoors/legacy", nil, "azurerm_frontdoor", ""},
		{"classic front door firewall policy", g + "Microsoft.Network/frontDoorWebApplicationFirewallPolicies/legacy", map[string]interface{}{"sku": map[string]interface{}{"name": "Classic_AzureFrontDoor"}}, "azurerm_frontdoor_firewall_policy", ""},
		{"application gateway", g + "Microsoft.Network/applicationGateways/ingress", nil, "azurerm_application_gateway", ""},
		{"application gateway firewall policy", g + "Microsoft.Network/ApplicationGatewayWebApplicationFirewallPolicies/waf", nil, "azurerm_web_application_firewall_policy", ""},
		{"log analytics workspace", g + "Microsoft.OperationalInsights/workspaces/logs", nil, "azurerm_log_analytics_workspace", ""},
		{"log analytics linked service", g + "Microsoft.OperationalInsights/workspaces/logs/linkedServices/automation", nil, "azurerm_log_analytics_linked_service", ""},
		{"log analytics data export", g + "Microsoft.OperationalInsights/workspaces/logs/dataExports/archive", nil, "azurerm_log_analytics_data_export_rule", ""},
		{"log analytics query pack", g + "Microsoft.OperationalInsights/querypacks/shared", nil, "azurerm_log_analytics_query_pack", ""},
		{"metric alert", g + "Microsoft.Insights/metricAlerts/cpu", nil, "azurerm_monitor_metric_alert", ""},
		{"activity log alert", g + "Microsoft.Insights/activityLogAlerts/deletes", nil, "azurerm_monitor_activity_log_alert", ""},
		{"scheduled query rule", g + "Microsoft.Insights/scheduledQueryRules/errors", map[string]interface{}{"kind": "LogAlert"}, "azurerm_monitor_scheduled_query_rules_alert_v2", ""},
		{"alert processing rule", g + "Microsoft.AlertsManagement/actionRules/maintenance", props(map[string]interface{}{"actions": []interface{}{map[string]interface{}{"actionType": "AddActionGroups"}}}), "azurerm_monitor_alert_processing_rule_action_group", ""},
		{"redis cache", g + "Microsoft.Cache/redis/sessions", nil, "azurerm_redis_cache", ""},
		{"redis firewall rule", g + "Microsoft.Cache/redis/sessions/firewallRules/office", nil, "azurerm_redis_firewall_rule", ""},
		{"redis linked server", g + "Microsoft.Cache/redis/sessions/linkedServers/replica", nil, "azurerm_redis_linked_server", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			body := map[string]interface{}{"id": tc.id}
			for k, v := range tc.properties {
				body[k] = v
			}
			listedResources := []azlist.AzureResource{listed(t, tc.id, body)}
			transport := providertest.New(answering(`{}`))
			query, sent := testLookup(t.Context(), transport, listedResources)
			resources := graphResources(listedResources, catalogue.MustBuiltin("azurerm"), query, nil)
			if len(resources) != 1 {
				t.Fatalf("got %d resources, want %s", len(resources), tc.wantType)
			}
			r := resources[0]
			if r.Address.Type != tc.wantType {
				t.Errorf("mapped to %s, want %s", r.Address.Type, tc.wantType)
			}
			wantID := tc.wantID
			if wantID == "" {
				wantID = tc.id
			}
			if !strings.EqualFold(r.Observed.ID, wantID) || strings.Count(r.Observed.ID, ";rev=") > 1 {
				t.Errorf("imported by %s, want %s", r.Observed.ID, wantID)
			}
			if sent.Load() != 0 || len(transport.Paths()) != 0 {
				t.Errorf("sent %d requests %v, want none", sent.Load(), transport.Paths())
			}
		})
	}
}

// Resource Manager lists a revision of an API Management API that isn't
// the current one by a name that has the revision, and aztft adds the
// revision again to the ID it imports the API by: it is imported by the
// ID with the revision once.
func TestSingleRevision(t *testing.T) {
	t.Parallel()
	const api = "/subscriptions/s/resourceGroups/rg/providers/Microsoft.ApiManagement/service/gw/apis/"
	for id, want := range map[string]string{
		api + "orders;rev=1":        api + "orders;rev=1",
		api + "orders;rev=2;rev=2":  api + "orders;rev=2",
		api + "orders":              api + "orders",
		api + "orders;rev=2;rev=3":  api + "orders;rev=2;rev=3",
		"/subscriptions/s/x;rev=4;": "/subscriptions/s/x;rev=4;",
	} {
		if got := singleRevision(id); got != want {
			t.Errorf("singleRevision(%q) = %q, want %q", id, got, want)
		}
	}
}

// The child types of the integration and operations services stay in the
// lister's schema once the types the import doesn't keep are pruned, so
// that azlist lists them under their parents.
func TestIntegrationChildTypesAreListed(t *testing.T) {
	t.Parallel()
	tree, err := azlist.BuildARMSchemaTree(azlist.ARMSchemaFile)
	if err != nil {
		t.Fatal(err)
	}
	withoutUnkeptChildren(tree, keptTypes(catalogue.MustBuiltin("azurerm"), func(string) bool { return true }))
	for _, armType := range []string{
		"Microsoft.ServiceBus/namespaces/authorizationRules",
		"Microsoft.ServiceBus/namespaces/queues",
		"Microsoft.ServiceBus/namespaces/queues/authorizationRules",
		"Microsoft.ServiceBus/namespaces/topics",
		"Microsoft.ServiceBus/namespaces/topics/authorizationRules",
		"Microsoft.ServiceBus/namespaces/topics/subscriptions",
		"Microsoft.ServiceBus/namespaces/topics/subscriptions/rules",
		"Microsoft.EventGrid/domains/topics",
		"Microsoft.EventGrid/systemTopics/eventSubscriptions",
		"Microsoft.EventHub/namespaces/authorizationRules",
		"Microsoft.EventHub/namespaces/eventhubs",
		"Microsoft.EventHub/namespaces/eventhubs/authorizationRules",
		"Microsoft.EventHub/namespaces/eventhubs/consumerGroups",
		"Microsoft.ApiManagement/service/apis",
		"Microsoft.ApiManagement/service/apis/operations",
		"Microsoft.ApiManagement/service/apis/policies",
		"Microsoft.ApiManagement/service/products",
		"Microsoft.ApiManagement/service/groups",
		"Microsoft.ApiManagement/service/subscriptions",
		"Microsoft.ApiManagement/service/namedValues",
		"Microsoft.ApiManagement/service/backends",
		"Microsoft.ApiManagement/service/loggers",
		"Microsoft.Cdn/profiles/afdEndpoints",
		"Microsoft.Cdn/profiles/afdEndpoints/routes",
		"Microsoft.Cdn/profiles/customDomains",
		"Microsoft.Cdn/profiles/originGroups",
		"Microsoft.Cdn/profiles/originGroups/origins",
		"Microsoft.Cdn/profiles/ruleSets",
		"Microsoft.Cdn/profiles/ruleSets/rules",
		"Microsoft.Cdn/profiles/securityPolicies",
		"Microsoft.OperationalInsights/workspaces/dataExports",
		"Microsoft.OperationalInsights/workspaces/linkedServices",
		"Microsoft.OperationalInsights/workspaces/savedSearches",
		"Microsoft.OperationalInsights/workspaces/tables",
		"Microsoft.Cache/redis/firewallRules",
		"Microsoft.Cache/redis/linkedServers",
	} {
		if !hasChildType(tree, armType) {
			t.Errorf("%s isn't listed under its parent", armType)
		}
	}
}

// hasChildType reports whether tree has the Resource Manager type armType
// as a child of its parent, whatever the case.
func hasChildType(tree azlist.ARMSchemaTree, armType string) bool {
	segments := strings.Split(strings.ToUpper(armType), "/")
	if len(segments) < 3 {
		return false
	}
	entry, ok := tree[strings.Join(segments[:2], "/")]
	for _, segment := range segments[2:] {
		if !ok {
			return false
		}
		entry, ok = entry.Children[segment]
	}
	return ok && entry != nil
}
