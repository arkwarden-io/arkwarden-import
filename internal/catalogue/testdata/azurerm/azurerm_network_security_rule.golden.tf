# azurerm_network_security_rule, from data/azurerm/azurerm.yaml

import {
  to = azurerm_network_security_rule.web_allow_http
  id = "/subscriptions/00000000-0000-0000-0000-000000000001/resourceGroups/rg-app/providers/Microsoft.Network/networkSecurityGroups/web/securityRules/allow-http"
}

import {
  to = azurerm_network_security_rule.web_deny_all
  id = "/subscriptions/00000000-0000-0000-0000-000000000001/resourceGroups/rg-app/providers/Microsoft.Network/networkSecurityGroups/web/securityRules/deny-all"
}

# Generated configuration, without the arguments the catalogue omits:
resource "azurerm_network_security_rule" "web_allow_http" {
  access                      = "Allow"
  destination_address_prefix  = "*"
  destination_port_range      = "80"
  direction                   = "Inbound"
  name                        = "allow-http"
  network_security_group_name = "web"
  priority                    = 100
  protocol                    = "Tcp"
  resource_group_name         = "rg-app"
  source_address_prefix       = "*"
  source_port_range           = "*"
}

resource "azurerm_network_security_rule" "web_deny_all" {
  access                      = "Deny"
  destination_address_prefix  = "*"
  destination_port_range      = "*"
  direction                   = "Inbound"
  name                        = "deny-all"
  network_security_group_name = "web"
  priority                    = 4096
  protocol                    = "*"
  resource_group_name         = "rg-app"
  source_address_prefix       = "*"
  source_port_range           = "*"
}
