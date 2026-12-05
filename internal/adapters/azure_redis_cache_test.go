// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"reflect"
	"strings"
	"testing"
)

const redisCluster = `resource "azurerm_redis_cache" "sessions" {
  capacity                      = 1
  family                        = "C"
  location                      = "westeurope"
  minimum_tls_version           = "1.2"
  name                          = "sessions"
  non_ssl_port_enabled          = false
  public_network_access_enabled = true
  resource_group_name           = azurerm_resource_group.app.name
  sku_name                      = "Standard"
  tags                          = { team = "web" }
  zones                         = null
  redis_configuration {
    authentication_enabled = true
    maxclients             = 1000
    maxmemory_policy       = "allkeys-lru"
    maxmemory_reserved     = 50
  }
}
resource "azurerm_redis_firewall_rule" "office" {
  end_ip              = "203.0.113.20"
  name                = "office"
  redis_cache_name    = azurerm_redis_cache.sessions.name
  resource_group_name = azurerm_resource_group.app.name
  start_ip            = "203.0.113.10"
}
`

func TestAzureRedisCacheMaps(t *testing.T) {
	t.Parallel()
	call, err := azureRedisCache.Map(cluster(t, redisCluster))
	if err != nil {
		t.Fatal(err)
	}
	got := render(t, azureRedisCache, call)
	for _, want := range []string{
		`name = "sessions"`,
		`location = "westeurope"`,
		"resource_group_name = azurerm_resource_group.app.name",
		`sku_name = "Standard"`,
		"capacity = 1",
		"enable_non_ssl_port = false",
		`tags = { team = "web" }`,
		// The module would put the cache in three zones otherwise.
		"zones = null",
		`redis_configuration = { enable_authentication = true maxmemory_policy = "allkeys-lru" maxmemory_reserved = 50 }`,
		`cache_firewall_rules = { "office" = { name = "office" start_ip = "203.0.113.10" end_ip = "203.0.113.20" } }`,
		"enable_telemetry = false",
	} {
		if !strings.Contains(got, squash(want)) {
			t.Errorf("call misses %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "maxclients") || strings.Contains(got, "family") {
		t.Errorf("the call sets what the module infers or the SKU decides:\n%s", got)
	}
	wantAddresses := map[string]string{
		"azurerm_redis_cache.sessions":       "azurerm_redis_cache.this",
		"azurerm_redis_firewall_rule.office": `azurerm_redis_firewall_rule.this["office"]`,
	}
	if !reflect.DeepEqual(call.Addresses, wantAddresses) {
		t.Errorf("addresses: %v", call.Addresses)
	}
	if outputs := call.Outputs["azurerm_redis_cache.sessions"]; outputs["id"] != "resource_id" || outputs["hostname"] != "resource.hostname" {
		t.Errorf("outputs: %v", outputs)
	}
}

// A Premium cache in a virtual network, with its identities, zones and
// patch schedule.
func TestAzureRedisCacheMapsAPremiumCache(t *testing.T) {
	t.Parallel()
	src := `resource "azurerm_redis_cache" "prem" {
  capacity            = 2
  family              = "P"
  location            = "westeurope"
  name                = "prem"
  resource_group_name = "app"
  shard_count         = 2
  sku_name            = "Premium"
  subnet_id           = azurerm_subnet.cache.id
  zones               = ["1", "2"]
  identity {
    identity_ids = [azurerm_user_assigned_identity.cache.id]
    type         = "SystemAssigned, UserAssigned"
  }
  patch_schedule {
    day_of_week    = "Sunday"
    start_hour_utc = 3
  }
}
`
	call, err := azureRedisCache.Map(cluster(t, src))
	if err != nil {
		t.Fatal(err)
	}
	got := render(t, azureRedisCache, call)
	for _, want := range []string{
		`sku_name = "Premium"`,
		"shard_count = 2",
		"subnet_resource_id = azurerm_subnet.cache.id",
		`zones = ["1", "2"]`,
		"managed_identities = { system_assigned = true user_assigned_resource_ids = [azurerm_user_assigned_identity.cache.id] }",
		`patch_schedule = [{ day_of_week = "Sunday" start_hour_utc = 3 }]`,
	} {
		if !strings.Contains(got, squash(want)) {
			t.Errorf("call misses %q:\n%s", want, got)
		}
	}
}

func TestAzureRedisCacheDeclines(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ from, to string }{
		"no location":                 {`  location                      = "westeurope"` + "\n", ""},
		"a family of another SKU":     {`family                        = "C"`, `family                        = "P"`},
		"a SKU that isn't literal":    {`sku_name                      = "Standard"`, "sku_name = var.sku"},
		"an unknown argument":         {`zones                         = null`, `zones = null` + "\n  timeouts {\n    create = \"1h\"\n  }"},
		"an identity of another type": {"  redis_configuration {", "  identity {\n    type = \"Other\"\n  }\n  redis_configuration {"},
		"a setting the module lacks":  {"    maxmemory_reserved     = 50", "    maxmemory_reserved     = 50\n    unknown_setting        = 1"},
		"another cache's rule":        {"redis_cache_name    = azurerm_redis_cache.sessions.name", "redis_cache_name    = azurerm_redis_cache.other.name"},
		"a rule in another group":     {"resource_group_name = azurerm_resource_group.app.name\n  start_ip", "resource_group_name = \"other\"\n  start_ip"},
		"a rule with no end":          {`  end_ip              = "203.0.113.20"` + "\n", ""},
	} {
		src := strings.Replace(redisCluster, tc.from, tc.to, 1)
		if src == redisCluster {
			t.Fatalf("%s: the replacement doesn't apply", name)
		}
		if _, err := azureRedisCache.Map(cluster(t, src)); !IsDecline(err) {
			t.Errorf("%s: got %v, want a decline", name, err)
		}
	}
}
