resource "azurerm_route" "app_to_nva" {
  address_prefix         = "10.1.0.0/16"
  name                   = "to-nva"
  next_hop_in_ip_address = "10.0.0.4"
  next_hop_type          = "virtualappliance"
  resource_group_name    = "rg-app"
  route_table_name       = "app"
}
