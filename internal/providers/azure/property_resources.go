// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package azure

import (
	"maps"
	"strings"

	"github.com/magodo/azlist/azlist"

	"github.com/arkwarden-io/arkwarden-import/internal/harvest"
)

// The Resource Manager types whose properties hold resources azurerm
// models apart from them, and the azurerm types of those.
const (
	azureFirewallType = "Microsoft.Network/azureFirewalls"
	keyVaultType      = "Microsoft.KeyVault/vaults"

	keyVaultAccessPolicyType = "azurerm_key_vault_access_policy"
)

// firewallRuleCollections are the lists of an Azure Firewall's classic
// rules, by property, each with the azurerm type of one of its collections:
// azurerm models them apart from the firewall, which has no inline rules.
// A firewall with a firewall policy holds its rules in the policy's rule
// collection groups instead, which are resources of their own.
var firewallRuleCollections = []struct{ property, typ string }{
	{"applicationRuleCollections", "azurerm_firewall_application_rule_collection"},
	{"networkRuleCollections", "azurerm_firewall_network_rule_collection"},
	{"natRuleCollections", "azurerm_firewall_nat_rule_collection"},
}

// propertyResources returns the resources azurerm models apart from the
// resource res is, which Resource Manager has no list for, and so neither
// azlist nor aztft finds: they are read from what res was listed with, so
// they take no request:
//
//   - A firewall's classic application, network and NAT rule collections,
//     imported by the collection's ID.
//   - A Key Vault's access policies, as azurerm_key_vault_access_policy,
//     imported by the vault's ID, the object ID and the application ID, if
//     any. A vault authorised through Azure RBAC has none that count, so
//     its policies, if any are left, aren't listed. The vault itself is
//     generated without its inline access_policy blocks (the catalogue omits
//     them): the provider can't manage a vault's policies inline and
//     through these resources at once.
//
// They carry the attributes of res, which the catalogue's skip rules read,
// such as its resource group's.
func propertyResources(res azlist.AzureResource, attributes map[string]string) []harvest.Resource {
	properties, _ := res.Properties["properties"].(map[string]interface{})
	if len(properties) == 0 {
		return nil
	}
	id := res.Id.String()
	name := lastSegment(id)
	record := func(importID, label, typ string) harvest.Resource {
		return harvest.Record(importID, name+"_"+label, typ, "azurerm", maps.Clone(attributes))
	}
	var resources []harvest.Resource
	switch {
	case strings.EqualFold(res.Id.TypeString(), azureFirewallType):
		for _, kind := range firewallRuleCollections {
			collections, _ := properties[kind.property].([]interface{})
			for _, c := range collections {
				collection, _ := c.(map[string]interface{})
				collectionName, _ := collection["name"].(string)
				if collectionName == "" {
					continue
				}
				resources = append(resources, record(id+"/"+kind.property+"/"+collectionName, collectionName, kind.typ))
			}
		}
	case strings.EqualFold(res.Id.TypeString(), keyVaultType):
		if rbac, _ := properties["enableRbacAuthorization"].(bool); rbac {
			return nil
		}
		policies, _ := properties["accessPolicies"].([]interface{})
		for _, p := range policies {
			policy, _ := p.(map[string]interface{})
			objectID, _ := policy["objectId"].(string)
			if objectID == "" {
				continue
			}
			importID := id + "/objectId/" + objectID
			if applicationID, _ := policy["applicationId"].(string); applicationID != "" {
				importID += "/applicationId/" + applicationID
			}
			resources = append(resources, record(importID, objectID, keyVaultAccessPolicyType))
		}
	}
	return resources
}
