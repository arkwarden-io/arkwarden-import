// Copyright 2026 Gabriel Ignat
// SPDX-License-Identifier: AGPL-3.0-only

package adapters

import (
	"reflect"
	"strings"
	"testing"
)

const serviceBusCluster = `resource "azurerm_servicebus_namespace" "bus" {
  capacity                      = 1
  local_auth_enabled            = true
  location                      = "westeurope"
  minimum_tls_version           = "1.2"
  name                          = "bus-app"
  premium_messaging_partitions  = 1
  public_network_access_enabled = true
  resource_group_name           = azurerm_resource_group.app.name
  sku                           = "Premium"
  tags                          = { team = "web" }
  identity {
    type = "SystemAssigned"
  }
  network_rule_set {
    default_action                = "Deny"
    ip_rules                      = ["203.0.113.0/24"]
    public_network_access_enabled = true
    trusted_services_allowed      = true
    network_rules {
      ignore_missing_vnet_service_endpoint = false
      subnet_id                            = azurerm_subnet.app.id
    }
  }
}
resource "azurerm_servicebus_namespace_authorization_rule" "send" {
  listen       = false
  manage       = false
  name         = "send"
  namespace_id = azurerm_servicebus_namespace.bus.id
  send         = true
}
`

func TestAzureServiceBusNamespaceMaps(t *testing.T) {
	t.Parallel()
	call, err := azureServiceBusNamespace.Map(cluster(t, serviceBusCluster))
	if err != nil {
		t.Fatal(err)
	}
	got := render(t, azureServiceBusNamespace, call)
	for _, want := range []string{
		`name = "bus-app"`,
		`location = "westeurope"`,
		"resource_group_name = azurerm_resource_group.app.name",
		`sku = "Premium"`,
		"capacity = 1",
		"premium_messaging_partitions = 1",
		`tags = { team = "web" }`,
		"managed_identities = { system_assigned = true }",
		`network_rule_config = { default_action = "Deny" cidr_or_ip_rules = ["203.0.113.0/24"] trusted_services_allowed = true network_rules = [{ subnet_id = azurerm_subnet.app.id }] }`,
		`authorization_rules = { "send" = { name = "send" send = true listen = false manage = false } }`,
		"enable_telemetry = false",
	} {
		if !strings.Contains(got, squash(want)) {
			t.Errorf("call misses %q:\n%s", want, got)
		}
	}
	wantAddresses := map[string]string{
		"azurerm_servicebus_namespace.bus":                     "azurerm_servicebus_namespace.this",
		"azurerm_servicebus_namespace_authorization_rule.send": `azurerm_servicebus_namespace_authorization_rule.this["send"]`,
	}
	if !reflect.DeepEqual(call.Addresses, wantAddresses) {
		t.Errorf("addresses: %v", call.Addresses)
	}
	if outputs := call.Outputs["azurerm_servicebus_namespace.bus"]; outputs["id"] != "resource_id" || outputs["endpoint"] != "resource.endpoint" {
		t.Errorf("outputs: %v", outputs)
	}
}

// A Standard namespace has a capacity and messaging partitions of 0, which
// the module sets itself and rejects as inputs.
func TestAzureServiceBusNamespaceLeavesZeroToTheModule(t *testing.T) {
	t.Parallel()
	src := `resource "azurerm_servicebus_namespace" "bus" {
  capacity                     = 0
  location                     = "westeurope"
  name                         = "bus-app"
  premium_messaging_partitions = 0
  resource_group_name          = "app"
  sku                          = "Standard"
}
`
	call, err := azureServiceBusNamespace.Map(cluster(t, src))
	if err != nil {
		t.Fatal(err)
	}
	got := render(t, azureServiceBusNamespace, call)
	if strings.Contains(got, "capacity") || strings.Contains(got, "premium_messaging_partitions") {
		t.Errorf("the call sets a zero the module rejects:\n%s", got)
	}
	if !strings.Contains(got, squash(`sku = "Standard"`)) {
		t.Errorf("the call leaves out the SKU, which the module defaults to Premium:\n%s", got)
	}
}

func TestAzureServiceBusNamespaceDeclines(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ from, to string }{
		"no SKU":                                {`  sku                           = "Premium"` + "\n", ""},
		"a customer-managed key":                {"  identity {", "  customer_managed_key {\n    identity_id = \"x\"\n    key_vault_key_id = \"y\"\n  }\n  identity {"},
		"a timeouts block":                      {"  identity {", "  timeouts {\n    create = \"1h\"\n  }\n  identity {"},
		"another public network access":         {"    public_network_access_enabled = true\n    trusted", "    public_network_access_enabled = false\n    trusted"},
		"a missing endpoint ignored":            {"ignore_missing_vnet_service_endpoint = false", "ignore_missing_vnet_service_endpoint = true"},
		"an identity of another type":           {`type = "SystemAssigned"`, `type = "Other"`},
		"another namespace's rule":              {"namespace_id = azurerm_servicebus_namespace.bus.id", "namespace_id = azurerm_servicebus_namespace.other.id"},
		"a rule with a name that isn't literal": {`name         = "send"`, "name = var.rule"},
		"an unknown argument":                   {`  tags                          = { team = "web" }`, `  tags = { team = "web" }` + "\n  unknown_setting = 1"},
	} {
		src := strings.Replace(serviceBusCluster, tc.from, tc.to, 1)
		if src == serviceBusCluster {
			t.Fatalf("%s: the replacement doesn't apply", name)
		}
		if _, err := azureServiceBusNamespace.Map(cluster(t, src)); !IsDecline(err) {
			t.Errorf("%s: got %v, want a decline", name, err)
		}
	}
}
