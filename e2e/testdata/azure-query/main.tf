# The resources the query service's end-to-end test creates in floci-az:
# application security groups, a type no lister lists, which the query
# service lists through Terraform's list resources, in a resource group of
# their own. Their tier tags differ, for a tag rule to decide between them. The provider reaches the emulator through the ARM_* variables
# the test sets.

terraform {
  required_providers {
    azurerm = {
      source  = "hashicorp/azurerm"
      version = "5.16.0"
    }
  }
}

provider "azurerm" {
  features {}
}

resource "azurerm_resource_group" "main" {
  name     = "arkwarden-import-e2e-query"
  location = "westeurope"
}

resource "azurerm_application_security_group" "web" {
  name                = "arkwarden-import-e2e-query-web"
  location            = azurerm_resource_group.main.location
  resource_group_name = azurerm_resource_group.main.name
  tags                = { tier = "web" }
}

resource "azurerm_application_security_group" "db" {
  name                = "arkwarden-import-e2e-query-db"
  location            = azurerm_resource_group.main.location
  resource_group_name = azurerm_resource_group.main.name
  tags                = { tier = "db" }
}

# Of types a lister lists too, for the test to compare what it finds with
# what Terraform's list resources return.
resource "azurerm_virtual_network" "main" {
  name                = "arkwarden-import-e2e-query-vnet"
  location            = azurerm_resource_group.main.location
  resource_group_name = azurerm_resource_group.main.name
  address_space       = ["10.20.0.0/16"]
}

resource "azurerm_network_security_group" "main" {
  name                = "arkwarden-import-e2e-query-nsg"
  location            = azurerm_resource_group.main.location
  resource_group_name = azurerm_resource_group.main.name
}

resource "azurerm_public_ip" "main" {
  name                = "arkwarden-import-e2e-query-ip"
  location            = azurerm_resource_group.main.location
  resource_group_name = azurerm_resource_group.main.name
  allocation_method   = "Static"
}

resource "azurerm_user_assigned_identity" "main" {
  name                = "arkwarden-import-e2e-query-identity"
  location            = azurerm_resource_group.main.location
  resource_group_name = azurerm_resource_group.main.name
}
