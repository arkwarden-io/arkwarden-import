terraform {
  required_version = ">= 1.5.0"

  required_providers {
    azurerm = {
      source  = "hashicorp/azurerm"
      version = "= 5.16.0"
    }
  }

  # The state lives in a storage account in the first sandbox
  # subscription, which state.sh creates and passes to terraform init:
  # Cloud Shell's home directory doesn't last. Both subscriptions'
  # workspaces share it.
  backend "azurerm" {}
}
