// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package azure

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/magodo/azlist/azlist"
	"github.com/magodo/aztft/aztft"

	"github.com/arkwarden-io/arkwarden-import/internal/catalogue"
	"github.com/arkwarden-io/arkwarden-import/internal/providers/providertest"
)

const matrixGroup = "/subscriptions/00000000-0000-0000-0000-000000000001/resourceGroups/rg1"

// A firewall's classic rule collections and a Key Vault's access policies
// come from the properties the listing returned them with, with no
// request, as azurerm_firewall_*_rule_collection and
// azurerm_key_vault_access_policy, imported by the IDs azurerm documents.
func TestGraphResourcesListsWhatPropertiesHold(t *testing.T) {
	t.Parallel()
	firewall := matrixGroup + "/providers/Microsoft.Network/azureFirewalls/fw"
	vault := matrixGroup + "/providers/Microsoft.KeyVault/vaults/kv"
	rbacVault := matrixGroup + "/providers/Microsoft.KeyVault/vaults/rbac"
	listedResources := []azlist.AzureResource{
		listed(t, firewall, map[string]interface{}{"properties": map[string]interface{}{
			"applicationRuleCollections": []interface{}{map[string]interface{}{"name": "web"}},
			"networkRuleCollections":     []interface{}{map[string]interface{}{"name": "dns"}, map[string]interface{}{"name": "ntp"}},
			"natRuleCollections":         []interface{}{map[string]interface{}{"name": "ssh"}},
		}}),
		listed(t, vault, map[string]interface{}{"tags": map[string]interface{}{"team": "sec"}, "properties": map[string]interface{}{
			"enableRbacAuthorization": false,
			"accessPolicies": []interface{}{
				map[string]interface{}{"objectId": "11111111-1111-1111-1111-111111111111", "tenantId": "t"},
				map[string]interface{}{"objectId": "22222222-2222-2222-2222-222222222222", "applicationId": "33333333-3333-3333-3333-333333333333"},
			},
		}}),
		listed(t, rbacVault, map[string]interface{}{"properties": map[string]interface{}{
			"enableRbacAuthorization": true,
			"accessPolicies":          []interface{}{map[string]interface{}{"objectId": "44444444-4444-4444-4444-444444444444"}},
		}}),
	}
	transport := providertest.New(answering(`{}`))
	query, sent := testLookup(t.Context(), transport, listedResources)
	resources := graphResources(listedResources, catalogue.MustBuiltin("azurerm"), query, nil)
	got := map[string]string{}
	for _, r := range resources {
		got[r.Observed.ID] = r.Address.Type
	}
	want := map[string]string{
		firewall: "azurerm_firewall",
		firewall + "/applicationRuleCollections/web":             "azurerm_firewall_application_rule_collection",
		firewall + "/networkRuleCollections/dns":                 "azurerm_firewall_network_rule_collection",
		firewall + "/networkRuleCollections/ntp":                 "azurerm_firewall_network_rule_collection",
		firewall + "/natRuleCollections/ssh":                     "azurerm_firewall_nat_rule_collection",
		vault:                                                    "azurerm_key_vault",
		vault + "/objectId/11111111-1111-1111-1111-111111111111": "azurerm_key_vault_access_policy",
		vault + "/objectId/22222222-2222-2222-2222-222222222222/applicationId/33333333-3333-3333-3333-333333333333": "azurerm_key_vault_access_policy",
		rbacVault: "azurerm_key_vault",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
	if sent.Load() != 0 || len(transport.Paths()) != 0 {
		t.Errorf("sent %d requests: %v, want none", sent.Load(), transport.Paths())
	}
	for _, r := range resources {
		if r.Address.Type == "azurerm_key_vault_access_policy" {
			if r.Observed.Attributes["tags.team"] != "sec" || r.Observed.Attributes["resource_group_name"] != "rg1" {
				t.Errorf("%s: attributes %v, want the vault's", r.Observed.ID, r.Observed.Attributes)
			}
			if !strings.HasPrefix(r.RawName, "kv_") {
				t.Errorf("%s: named %q, want one after the vault", r.Observed.ID, r.RawName)
			}
		}
	}
}

// The types aztfexport's users found missing (#649, #3, #295, #291, #602,
// #444), each by how the import gets it: aztft maps it from its ID,
// whatever Resource Graph or azlist list; a lister reads it from the
// properties of what it is part of; or it is left out, for the reason.
func TestAztfexportTypeMatrix(t *testing.T) {
	t.Parallel()
	network := matrixGroup + "/providers/Microsoft.Network"
	for _, tc := range []struct{ id, want string }{
		{matrixGroup + "/providers/Microsoft.Cache/redis/cache", "azurerm_redis_cache"},
		{matrixGroup + "/providers/Microsoft.ApiManagement/service/apim", "azurerm_api_management"},
		{matrixGroup + "/providers/Microsoft.Sql/servers/sql/elasticPools/pool", "azurerm_mssql_elasticpool"},
		{network + "/azureFirewalls/fw/applicationRuleCollections/web", "azurerm_firewall_application_rule_collection"},
		{network + "/azureFirewalls/fw/networkRuleCollections/dns", "azurerm_firewall_network_rule_collection"},
		{network + "/azureFirewalls/fw/natRuleCollections/ssh", "azurerm_firewall_nat_rule_collection"},
	} {
		types, _, _, err := aztft.QueryTypeAndId(tc.id, nil)
		if err != nil || !slices.ContainsFunc(types, func(typ aztft.Type) bool { return typ.TFType == tc.want }) {
			t.Errorf("%s: aztft maps it to %v (%v), want %s", tc.id, types, err, tc.want)
		}
	}
}

// A network interface listed with a network security group maps to the
// interface and to azurerm_network_interface_security_group_association,
// from the listing alone (aztft reads the group from the interface's
// properties, which Resource Graph returned).
func TestNetworkInterfaceGroupAssociationComesWithTheInterface(t *testing.T) {
	t.Parallel()
	nic := matrixGroup + "/providers/Microsoft.Network/networkInterfaces/vm1-nic"
	nsg := matrixGroup + "/providers/Microsoft.Network/networkSecurityGroups/web"
	listedResources := []azlist.AzureResource{
		listed(t, nic, map[string]interface{}{"id": nic, "name": "vm1-nic", "properties": map[string]interface{}{
			"networkSecurityGroup": map[string]interface{}{"id": nsg},
		}}),
	}
	transport := providertest.New(answering(`{}`))
	query, _ := testLookup(t.Context(), transport, listedResources)
	resources := graphResources(listedResources, catalogue.MustBuiltin("azurerm"), query, nil)
	var got []string
	for _, r := range resources {
		got = append(got, r.Address.Type+" "+r.Observed.ID)
	}
	slices.Sort(got)
	want := []string{
		"azurerm_network_interface " + nic,
		"azurerm_network_interface_security_group_association " + nic + "|" + nsg,
	}
	if !slices.Equal(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}
