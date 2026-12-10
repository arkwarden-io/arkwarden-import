// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// azureServiceBusNamespace maps a Service Bus namespace and its
// namespace-level authorization rules onto Azure Verified Modules' Service
// Bus namespace module. Release 0.5.0, the newest, accepts azurerm below 5
// only (see azureUserAssignedIdentity): until a release accepts azurerm 5
// the namespace stays in the root as a plain resource, and --modules
// latest-untested calls the module before then. The module can also
// create queues, topics and their subscriptions, through inputs that set
// each of their arguments only for the SKUs that have them; the adapter
// leaves those resources in the root, referring to the call's resource_id,
// where the plan stays exactly what Azure has.
//
// The module's default SKU is Premium, so the adapter always passes the
// SKU. It declines a namespace with a customer-managed key or a timeouts
// block, which it doesn't map, and a network rule set whose public network
// access differs from the namespace's, which the module sets from one
// input. A capacity or a number of messaging partitions of 0, which
// Standard and Basic namespaces have, is left to the module, which sets 0
// itself and rejects it as an input.
var azureServiceBusNamespace = Adapter{
	Source:   "Azure/avm-res-servicebus-namespace/azurerm",
	Version:  "0.5.0",
	Anchor:   "azurerm_servicebus_namespace",
	Members:  []string{"azurerm_servicebus_namespace_authorization_rule"},
	Repeated: []string{"azurerm_servicebus_namespace_authorization_rule"},
	Inputs: []string{
		"authorization_rules", "capacity", "enable_telemetry", "local_auth_enabled", "location",
		"managed_identities", "minimum_tls_version", "name", "network_rule_config",
		"premium_messaging_partitions", "public_network_access_enabled", "resource_group_name", "sku", "tags",
	},
	Outputs:   []string{"resource", "resource_id"},
	Providers: []string{"azapi"},
	Targets:   []string{"azurerm_servicebus_namespace.this", "azurerm_servicebus_namespace_authorization_rule.this"},
	Map:       mapAzureServiceBusNamespace,
	// The module's variables' defaults, from its variables.tf.
	Defaults: map[string]cty.Value{
		"local_auth_enabled":            cty.True,
		"minimum_tls_version":           cty.StringVal("1.2"),
		"public_network_access_enabled": cty.True,
		"sku":                           cty.StringVal("Premium"),
	},
	// The module sets these from the inputs as they are (main.tf).
	Inverse: map[string]string{
		"azurerm_servicebus_namespace.this.local_auth_enabled":            "local_auth_enabled",
		"azurerm_servicebus_namespace.this.minimum_tls_version":           "minimum_tls_version",
		"azurerm_servicebus_namespace.this.public_network_access_enabled": "public_network_access_enabled",
		"azurerm_servicebus_namespace.this.sku":                           "sku",
		"azurerm_servicebus_namespace.this.tags":                          "tags",
		"azurerm_servicebus_namespace_authorization_rule.this.manage":     "authorization_rules[each.key].manage",
	},
}

func mapAzureServiceBusNamespace(c Cluster) (*Call, error) {
	call := &Call{
		Addresses: map[string]string{c.Anchor.Address(): "azurerm_servicebus_namespace.this"},
		Outputs: map[string]map[string]string{c.Anchor.Address(): {
			"default_primary_connection_string":   "resource.default_primary_connection_string",
			"default_primary_key":                 "resource.default_primary_key",
			"default_secondary_connection_string": "resource.default_secondary_connection_string",
			"default_secondary_key":               "resource.default_secondary_key",
			"endpoint":                            "resource.endpoint",
			"id":                                  "resource_id",
			"location":                            "resource.location",
			"name":                                "resource.name",
		}},
	}
	namespace := Read(c.Anchor.Address(), c.Anchor.Body)
	if err := namespace.Require(call, Pair{"name", "name"}, Pair{"location", "location"}, Pair{"resource_group_name", "resource_group_name"}, Pair{"sku", "sku"}); err != nil {
		return nil, err
	}
	namespace.CopyAs(call,
		Pair{"local_auth_enabled", "local_auth_enabled"},
		Pair{"minimum_tls_version", "minimum_tls_version"},
		Pair{"public_network_access_enabled", "public_network_access_enabled"},
		Pair{"tags", "tags"},
	)
	for _, p := range []Pair{{"capacity", "capacity"}, {"premium_messaging_partitions", "premium_messaging_partitions"}} {
		value, ok := namespace.Attr(p.Arg)
		if !ok {
			continue
		}
		if n, isLiteral := literal(value); isLiteral && n.Type() == cty.Number && n.RawEquals(cty.NumberIntVal(0)) {
			continue
		}
		call.Set(p.Input, value)
	}

	identities, err := azureManagedIdentities(namespace)
	if err != nil {
		return nil, err
	}
	if identities != nil {
		call.Set("managed_identities", identities)
	}

	rules, err := namespace.Block("network_rule_set")
	if err != nil {
		return nil, err
	}
	if rules != nil {
		config, err := serviceBusNetworkRules(rules, mustAttr(namespace, "public_network_access_enabled"))
		if err != nil {
			return nil, err
		}
		if !config.Empty() {
			call.Set("network_rule_config", config.Tokens())
		}
	}
	if err := namespace.Done(); err != nil {
		return nil, err
	}

	var authorizations []hclwrite.ObjectAttrTokens
	keys := map[string]bool{}
	for _, m := range c.Members {
		r := Read(m.Address(), m.Body)
		if !r.RefersTo("namespace_id", c.Anchor) {
			return nil, Declinef("%s isn't in %s", m.Address(), c.Anchor.Address())
		}
		nameTokens, _ := r.Attr("name")
		name, isLiteral := literalString(nameTokens)
		if !isLiteral {
			return nil, Declinef("%s has no literal name to key it by", m.Address())
		}
		if keys[name] {
			return nil, Declinef("%s has two authorization rules named %s", c.Anchor.Address(), name)
		}
		keys[name] = true
		var rule Object
		rule.Set("name", nameTokens)
		rule.Copy(r, "send", "listen", "manage")
		if err := r.Done(); err != nil {
			return nil, err
		}
		authorizations = append(authorizations, hclwrite.ObjectAttrTokens{Name: hclwrite.TokensForValue(cty.StringVal(name)), Value: rule.Tokens()})
		address, err := indexedAddress("azurerm_servicebus_namespace_authorization_rule.this", name)
		if err != nil {
			return nil, err
		}
		call.Addresses[m.Address()] = address
	}
	if len(authorizations) > 0 {
		call.Set("authorization_rules", hclwrite.TokensForObject(authorizations))
	}
	call.Set("enable_telemetry", hclwrite.TokensForValue(cty.False))
	return call, nil
}

// serviceBusNetworkRules reads a namespace's network_rule_set block as the
// module's network_rule_config input. The module sets the block's public
// network access from the namespace's, and never ignores a missing service
// endpoint, so a block that says otherwise is declined.
func serviceBusNetworkRules(rules *Reader, namespacePublic hclwrite.Tokens) (Object, error) {
	var config Object
	rules.CopyAs(&config,
		Pair{"default_action", "default_action"},
		Pair{"ip_rules", "cidr_or_ip_rules"},
		Pair{"trusted_services_allowed", "trusted_services_allowed"},
	)
	if public, ok := rules.Attr("public_network_access_enabled"); ok {
		same := sameTokens(public, namespacePublic)
		if namespacePublic == nil {
			on, isLiteral := literalBool(public)
			same = isLiteral && on
		}
		if !same {
			return config, Declinef("%s has public network access other than the namespace's, which the module sets for both", rules.path)
		}
	}
	var subnets []hclwrite.Tokens
	for _, b := range rules.Blocks("network_rules") {
		b.IgnoreDefault("ignore_missing_vnet_service_endpoint", cty.False)
		var subnet Object
		subnetID, ok := b.Attr("subnet_id")
		if !ok {
			return config, Declinef("%s has no subnet_id", b.path)
		}
		subnet.Set("subnet_id", subnetID)
		subnets = append(subnets, subnet.Tokens())
	}
	if len(subnets) > 0 {
		config.Set("network_rules", hclwrite.TokensForTuple(subnets))
	}
	return config, rules.Done()
}
