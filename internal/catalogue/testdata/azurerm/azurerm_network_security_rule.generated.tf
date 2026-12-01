resource "azurerm_network_security_rule" "web_allow_http" {
  access                      = "allow"
  destination_address_prefix  = "*"
  destination_port_range      = "80"
  direction                   = "inbound"
  name                        = "allow-http"
  network_security_group_name = "web"
  priority                    = 100
  protocol                    = "tcp"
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
