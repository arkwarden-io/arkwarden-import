// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"strings"

	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/hashicorp/hcl/v2/hclwrite"
	"github.com/zclconf/go-cty/cty"
)

// azureRedisCache maps an Azure Cache for Redis and its firewall rules
// onto Azure Verified Modules' Redis cache module, which keys the rules by
// an arbitrary key (the rule's name, here). Release 0.5.0, the newest,
// accepts azurerm below 5 only (see azureUserAssignedIdentity): until a
// release accepts azurerm 5 the cache stays in the root as a plain
// resource, and --modules latest-untested calls the module before then.
//
// The module's defaults differ from the provider's for the SKU (Premium),
// the capacity (2) and the zones (all three), so the adapter always passes
// them, zones as null where the cache has none. It declines a cache with
// settings the module has no input for (a timeouts block), and one whose
// family isn't the one the module infers from the SKU. The module names the
// identity block managed_identities, a subnet subnet_resource_id, and the
// authentication setting of the redis_configuration block
// enable_authentication.
var azureRedisCache = Adapter{
	Source:   "Azure/avm-res-cache-redis/azurerm",
	Version:  "0.5.0",
	Anchor:   "azurerm_redis_cache",
	Members:  []string{"azurerm_redis_firewall_rule"},
	Repeated: []string{"azurerm_redis_firewall_rule"},
	Inputs: []string{
		"access_keys_authentication_enabled", "cache_firewall_rules", "capacity", "enable_non_ssl_port",
		"enable_telemetry", "location", "managed_identities", "minimum_tls_version", "name", "patch_schedule",
		"private_static_ip_address", "public_network_access_enabled", "redis_configuration", "redis_version",
		"replicas_per_master", "replicas_per_primary", "resource_group_name", "shard_count", "sku_name",
		"subnet_resource_id", "tags", "tenant_settings", "zones",
	},
	Outputs:   []string{"name", "resource", "resource_id"},
	Providers: []string{"azapi"},
	Targets:   []string{"azurerm_redis_cache.this", "azurerm_redis_firewall_rule.this"},
	Map:       mapAzureRedisCache,
	// The module's variables' defaults, from its variables.tf.
	Defaults: map[string]cty.Value{
		"capacity":                      cty.NumberIntVal(2),
		"enable_non_ssl_port":           cty.False,
		"minimum_tls_version":           cty.StringVal("1.2"),
		"public_network_access_enabled": cty.True,
		"sku_name":                      cty.StringVal("Premium"),
	},
	// The module sets these from the inputs as they are
	// (main.rediscache.tf, main.firewallrules.tf).
	Inverse: map[string]string{
		"azurerm_redis_cache.this.access_keys_authentication_enabled": "access_keys_authentication_enabled",
		"azurerm_redis_cache.this.capacity":                           "capacity",
		"azurerm_redis_cache.this.minimum_tls_version":                "minimum_tls_version",
		"azurerm_redis_cache.this.non_ssl_port_enabled":               "enable_non_ssl_port",
		"azurerm_redis_cache.this.public_network_access_enabled":      "public_network_access_enabled",
		"azurerm_redis_cache.this.shard_count":                        "shard_count",
		"azurerm_redis_cache.this.sku_name":                           "sku_name",
		"azurerm_redis_cache.this.tags":                               "tags",
		"azurerm_redis_firewall_rule.this.end_ip":                     "cache_firewall_rules[each.key].end_ip",
		"azurerm_redis_firewall_rule.this.start_ip":                   "cache_firewall_rules[each.key].start_ip",
	},
}

// azureRedisConfiguration pairs the arguments of a cache's
// redis_configuration block with the fields of the module's input of the
// same name, which renames two of them.
var azureRedisConfiguration = []Pair{
	{"active_directory_authentication_enabled", "active_directory_authentication_enabled"},
	{"aof_backup_enabled", "aof_backup_enabled"},
	{"aof_storage_connection_string_0", "aof_storage_connection_string_0"},
	{"aof_storage_connection_string_1", "aof_storage_connection_string_1"},
	{"authentication_enabled", "enable_authentication"},
	{"data_persistence_authentication_method", "data_persistence_authentication_method"},
	{"maxfragmentationmemory_reserved", "maxfragmentationmemory_reserved"},
	{"maxmemory_delta", "maxmemory_delta"},
	{"maxmemory_policy", "maxmemory_policy"},
	{"maxmemory_reserved", "maxmemory_reserved"},
	{"notify_keyspace_events", "notify_keyspace_events"},
	{"rdb_backup_enabled", "rdb_backup_enabled"},
	{"rdb_backup_frequency", "rdb_backup_frequency"},
	{"rdb_backup_max_snapshot_count", "rdb_backup_max_snapshot_count"},
	{"rdb_storage_connection_string", "rdb_storage_connection_string"},
	{"storage_account_subscription_id", "storage_account_subscription_resource_id"},
}

func mapAzureRedisCache(c Cluster) (*Call, error) {
	call := &Call{
		Addresses: map[string]string{c.Anchor.Address(): "azurerm_redis_cache.this"},
		Outputs: map[string]map[string]string{c.Anchor.Address(): {
			"hostname":                    "resource.hostname",
			"id":                          "resource_id",
			"location":                    "resource.location",
			"name":                        "name",
			"port":                        "resource.port",
			"primary_access_key":          "resource.primary_access_key",
			"primary_connection_string":   "resource.primary_connection_string",
			"secondary_access_key":        "resource.secondary_access_key",
			"secondary_connection_string": "resource.secondary_connection_string",
			"ssl_port":                    "resource.ssl_port",
		}},
	}
	cache := Read(c.Anchor.Address(), c.Anchor.Body)
	if err := cache.Require(call, Pair{"name", "name"}, Pair{"location", "location"}, Pair{"resource_group_name", "resource_group_name"}, Pair{"sku_name", "sku_name"}, Pair{"capacity", "capacity"}); err != nil {
		return nil, err
	}
	// The module infers the family from the SKU: C for Basic and Standard,
	// P for Premium.
	sku, isLiteral := literalString(mustAttr(cache, "sku_name"))
	if !isLiteral {
		return nil, Declinef("%s has no literal SKU, which the module infers the family from", c.Anchor.Address())
	}
	wantFamily := "P"
	if sku == "Basic" || sku == "Standard" {
		wantFamily = "C"
	}
	if family, isLiteral := literalString(mustAttr(cache, "family")); !isLiteral || family != wantFamily {
		return nil, Declinef("%s has a family other than %s, which the module infers from the %s SKU", c.Anchor.Address(), wantFamily, sku)
	}
	cache.CopyAs(call,
		Pair{"access_keys_authentication_enabled", "access_keys_authentication_enabled"},
		Pair{"minimum_tls_version", "minimum_tls_version"},
		Pair{"non_ssl_port_enabled", "enable_non_ssl_port"},
		Pair{"private_static_ip_address", "private_static_ip_address"},
		Pair{"public_network_access_enabled", "public_network_access_enabled"},
		Pair{"redis_version", "redis_version"},
		Pair{"replicas_per_master", "replicas_per_master"},
		Pair{"replicas_per_primary", "replicas_per_primary"},
		Pair{"shard_count", "shard_count"},
		Pair{"subnet_id", "subnet_resource_id"},
		Pair{"tags", "tags"},
		Pair{"tenant_settings", "tenant_settings"},
	)
	// The module puts the cache in all three zones unless told otherwise.
	if zones, ok := cache.Attr("zones"); ok {
		call.Set("zones", zones)
	} else {
		call.Set("zones", hclwrite.Tokens{{Type: hclsyntax.TokenIdent, Bytes: []byte("null")}})
	}

	identities, err := azureManagedIdentities(cache)
	if err != nil {
		return nil, err
	}
	if identities != nil {
		call.Set("managed_identities", identities)
	}

	var schedules []hclwrite.Tokens
	for _, b := range cache.Blocks("patch_schedule") {
		var schedule Object
		for _, p := range []Pair{{"day_of_week", "day_of_week"}, {"maintenance_window", "maintenance_window"}, {"start_hour_utc", "start_hour_utc"}} {
			if value, ok := b.Attr(p.Arg); ok {
				schedule.Set(p.Input, value)
			}
		}
		schedules = append(schedules, schedule.Tokens())
	}
	if len(schedules) > 0 {
		call.Set("patch_schedule", hclwrite.TokensForTuple(schedules))
	}

	configuration, err := cache.Block("redis_configuration")
	if err != nil {
		return nil, err
	}
	if configuration != nil {
		var object Object
		// Read-only: the SKU decides how many clients a cache accepts.
		configuration.Ignore("maxclients")
		configuration.CopyAs(&object, azureRedisConfiguration...)
		if !object.Empty() {
			call.Set("redis_configuration", object.Tokens())
		}
		if err := configuration.Done(); err != nil {
			return nil, err
		}
	}
	if err := cache.Done(); err != nil {
		return nil, err
	}

	if err := redisFirewallRules(c, call); err != nil {
		return nil, err
	}
	call.Set("enable_telemetry", hclwrite.TokensForValue(cty.False))
	return call, nil
}

// redisFirewallRules maps the cache's firewall rules onto the module's
// cache_firewall_rules, keyed by name.
func redisFirewallRules(c Cluster, call *Call) error {
	var rules []hclwrite.ObjectAttrTokens
	keys := map[string]bool{}
	for _, m := range c.Members {
		r := Read(m.Address(), m.Body)
		if !r.RefersTo("redis_cache_name", c.Anchor) {
			return Declinef("%s isn't in %s", m.Address(), c.Anchor.Address())
		}
		if group := mustAttr(r, "resource_group_name"); !sameTokens(group, mustAttr(Read("", c.Anchor.Body), "resource_group_name")) {
			return Declinef("%s is in another resource group than %s", m.Address(), c.Anchor.Address())
		}
		nameTokens, _ := r.Attr("name")
		name, isLiteral := literalString(nameTokens)
		if !isLiteral {
			return Declinef("%s has no literal name to key it by", m.Address())
		}
		if keys[name] {
			return Declinef("%s has two firewall rules named %s", c.Anchor.Address(), name)
		}
		keys[name] = true
		var rule Object
		rule.Set("name", nameTokens)
		for _, arg := range []string{"start_ip", "end_ip"} {
			value, ok := r.Attr(arg)
			if !ok {
				return Declinef("%s has no %s", m.Address(), arg)
			}
			rule.Set(arg, value)
		}
		if err := r.Done(); err != nil {
			return err
		}
		rules = append(rules, hclwrite.ObjectAttrTokens{Name: hclwrite.TokensForValue(cty.StringVal(name)), Value: rule.Tokens()})
		address, err := indexedAddress("azurerm_redis_firewall_rule.this", name)
		if err != nil {
			return err
		}
		call.Addresses[m.Address()] = address
	}
	if len(rules) > 0 {
		call.Set("cache_firewall_rules", hclwrite.TokensForObject(rules))
	}
	return nil
}

// azureManagedIdentities reads a resource's identity block as Azure
// Verified Modules' managed_identities input: whether the system-assigned
// identity is on, and the user-assigned identities' IDs. It returns nil
// for a resource with no identity block, and declines a type it doesn't
// know, or user-assigned identities without IDs.
func azureManagedIdentities(r *Reader) (hclwrite.Tokens, error) {
	identity, err := r.Block("identity")
	if err != nil || identity == nil {
		return nil, err
	}
	typeTokens, _ := identity.Attr("type")
	kind, ok := literalString(typeTokens)
	if !ok {
		return nil, Declinef("%s has an identity whose type isn't a literal", identity.path)
	}
	var object Object
	for _, part := range strings.Split(kind, ",") {
		switch strings.TrimSpace(part) {
		case "SystemAssigned":
			object.Set("system_assigned", hclwrite.TokensForValue(cty.True))
		case "UserAssigned":
			ids, ok := identity.Attr("identity_ids")
			if !ok {
				return nil, Declinef("%s has user-assigned identities without identity_ids", identity.path)
			}
			object.Set("user_assigned_resource_ids", ids)
		default:
			return nil, Declinef("%s has an identity of type %q, which the module can't set", identity.path, kind)
		}
	}
	if err := identity.Done(); err != nil {
		return nil, err
	}
	return object.Tokens(), nil
}
