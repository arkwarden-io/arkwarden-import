# azurerm_route, from data/azurerm/azurerm.yaml

import {
  to = azurerm_route.app_to_nva
  id = "/subscriptions/00000000-0000-0000-0000-000000000001/resourceGroups/rg-app/providers/Microsoft.Network/routeTables/app/routes/to-nva"
}

# Generated configuration, without the arguments the catalogue omits:
resource "azurerm_route" "app_to_nva" {
  address_prefix         = "10.1.0.0/16"
  name                   = "to-nva"
  next_hop_in_ip_address = "10.0.0.4"
  next_hop_type          = "VirtualAppliance"
  resource_group_name    = "rg-app"
  route_table_name       = "app"
}
