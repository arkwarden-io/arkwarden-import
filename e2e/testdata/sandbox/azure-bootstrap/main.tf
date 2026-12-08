# What the Azure sandbox (the sandbox-azure workflow, TestSandboxAzure in
# e2e/sandbox_azure_test.go) needs in a subscription. Its owner applies it
# once, in Azure Cloud Shell, signed in as an Owner of the subscription
# (see e2e/README.md):
#
# - arkwarden-import-ci-fixture, a user-assigned managed identity that creates
#   and destroys the estate. It is Contributor on the estate's resource
#   group alone, and may manage the group's management locks, which
#   Contributor can't, and is User Access Administrator on it, for the
#   estate's role assignments and custom role: it can't change anything
#   else in the subscription.
# - arkwarden-import-ci-readonly, a user-assigned managed identity that
#   imports the estate. permissions/azure, the template users apply,
#   grants it what it grants users: Reader on the whole subscription.
#
# Both trust the GitHub OIDC tokens of the repository's sandbox
# environment, through federated identity credentials, and the fixture
# those of the sandbox-cleanup environment too, for the scheduled clean-up:
# no secret is stored, and no app registration (nor the Entra ID rights
# to make one) is needed.
#
# A second subscription (slot = "second"), in the same tenant, holds the
# prod half of the environments estate: the same identities and resource
# group again, its own. Its bootstrap gives the first subscription's
# read-only identity Reader on it as well, for the estate's first import,
# which reads both subscriptions with one sign-in.

provider "azurerm" {
  features {}
  subscription_id = var.subscription_id

  # What the estate creates. Version 5 of the provider registers nothing
  # by default, and the fixture identity can't register providers itself.
  resource_providers_to_register = [
    "Microsoft.Compute",
    "Microsoft.ContainerRegistry",
    "Microsoft.DBforPostgreSQL",
    "Microsoft.EventHub",
    "Microsoft.KeyVault",
    "Microsoft.ManagedIdentity",
    "Microsoft.Network",
    "Microsoft.OperationalInsights",
    "Microsoft.ServiceBus",
    "Microsoft.Storage",
    "Microsoft.Web",
  ]
}

data "azurerm_client_config" "current" {}

locals {
  github_issuer   = "https://token.actions.githubusercontent.com"
  github_audience = "api://AzureADTokenExchange"
  tags            = { project = "arkwarden-import-sandbox" }

  # Custom role names are unique in the tenant, which the second
  # subscription shares.
  lock_role_name = var.slot == "" ? "arkwarden-import sandbox lock operator" : "arkwarden-import sandbox lock operator (${var.slot})"
}

resource "azurerm_resource_group" "identities" {
  name     = var.identity_resource_group
  location = var.location
  tags     = local.tags
}

# The estate's resource group, which the test imports with
# --resource-group. Its tags are part of what the import must keep, which
# the emulator can't show: floci-az drops resource groups' tags.
resource "azurerm_resource_group" "estate" {
  name     = var.estate_resource_group
  location = var.location
  tags     = merge(local.tags, { purpose = "arkwarden-import-sandbox-estate" })
}

# Creates and destroys the estate.
resource "azurerm_user_assigned_identity" "fixture" {
  name                = "arkwarden-import-ci-fixture"
  location            = var.location
  resource_group_name = azurerm_resource_group.identities.name
  tags                = local.tags
}

# Imports the estate, with what permissions/azure grants.
resource "azurerm_user_assigned_identity" "readonly" {
  name                = "arkwarden-import-ci-readonly"
  location            = var.location
  resource_group_name = azurerm_resource_group.identities.name
  tags                = local.tags
}

resource "azurerm_federated_identity_credential" "fixture" {
  name                      = "github-sandbox"
  user_assigned_identity_id = azurerm_user_assigned_identity.fixture.id
  audience                  = [local.github_audience]
  issuer                    = local.github_issuer
  subject                   = var.github_subject
}

# The scheduled clean-up (sandbox-leftovers.yml) signs in as the fixture
# alone, from the sandbox-cleanup environment, which deploys from main and
# needs no approval: it deletes what the sweeps cover and lists what is
# left.
resource "azurerm_federated_identity_credential" "fixture_cleanup" {
  name                      = "github-sandbox-cleanup"
  user_assigned_identity_id = azurerm_user_assigned_identity.fixture.id
  audience                  = [local.github_audience]
  issuer                    = local.github_issuer
  subject                   = var.github_cleanup_subject
}

resource "azurerm_federated_identity_credential" "readonly" {
  name                      = "github-sandbox"
  user_assigned_identity_id = azurerm_user_assigned_identity.readonly.id
  audience                  = [local.github_audience]
  issuer                    = local.github_issuer
  subject                   = var.github_subject
}

# Contributor on the estate's resource group alone: the estate lives in
# that group, so the fixture can create and delete everything in it, but
# not the group itself, nor anything outside it. Creating resource groups
# would take a role on the whole subscription, which Azure can't limit to
# names under a prefix.
resource "azurerm_role_assignment" "fixture_contributor" {
  scope                = azurerm_resource_group.estate.id
  role_definition_name = "Contributor"
  principal_id         = azurerm_user_assigned_identity.fixture.principal_id
  principal_type       = "ServicePrincipal"
  description          = "arkwarden-import sandbox: create and destroy the estate."
}

# Contributor can't create or delete management locks
# (Microsoft.Authorization/*/Write and */Delete are among its NotActions),
# and the estate holds one.
resource "azurerm_role_definition" "locks" {
  name        = local.lock_role_name
  scope       = azurerm_resource_group.estate.id
  description = "Create and delete the management locks of the arkwarden-import sandbox estate."

  permissions {
    actions = [
      "Microsoft.Authorization/locks/read",
      "Microsoft.Authorization/locks/write",
      "Microsoft.Authorization/locks/delete",
    ]
  }

  assignable_scopes = [azurerm_resource_group.estate.id]
}

resource "azurerm_role_assignment" "fixture_locks" {
  scope              = azurerm_resource_group.estate.id
  role_definition_id = azurerm_role_definition.locks.role_definition_resource_id
  principal_id       = azurerm_user_assigned_identity.fixture.principal_id
  principal_type     = "ServicePrincipal"
  description        = "arkwarden-import sandbox: create and delete the estate's management lock."
}

# The estate assigns roles to its identity, one of them a custom role it
# defines, which Contributor can't (Microsoft.Authorization/*/Write is
# among its NotActions). Role Based Access Control Administrator can
# assign roles but not define them (Microsoft.Authorization/roleDefinitions/write),
# so the fixture is User Access Administrator, on the estate's resource
# group alone: what it grants and defines is limited to that group.
resource "azurerm_role_assignment" "fixture_access" {
  scope                = azurerm_resource_group.estate.id
  role_definition_name = "User Access Administrator"
  principal_id         = azurerm_user_assigned_identity.fixture.principal_id
  principal_type       = "ServicePrincipal"
  description          = "arkwarden-import sandbox: assign roles in the estate, and define the custom role it assigns."
}

# The template users apply, as they apply it: the sandbox validates it.
module "readonly" {
  source = "../../../../permissions/azure"

  subscription_id = var.subscription_id
  principal_id    = azurerm_user_assigned_identity.readonly.principal_id
}

# The second subscription's: the first subscription's read-only identity
# reads it too, with the Reader role permissions/azure grants, for the
# environments estate's first import. The template's module configures a
# provider of its own, so it can't be counted: this is its assignment.
resource "azurerm_role_assignment" "first_readonly" {
  count = var.first_readonly_principal_id == "" ? 0 : 1

  scope                = "/subscriptions/${var.subscription_id}"
  role_definition_name = "Reader"
  principal_id         = var.first_readonly_principal_id
  principal_type       = "ServicePrincipal"
  description          = "arkwarden-import sandbox: the first subscription's read-only identity, for the environments estate's first import."
}

# Reads the bootstrap's own Terraform state, for the graph-dogfood workflow
# (arkwarden-graph's azblob:// reader), in the first subscription alone:
# the storage account state.sh creates is there, and the second
# subscription's workspace is in it too. The read-only identity needs no
# new role on the subscription: Storage Blob Data Reader on the state's
# container lists and reads its blobs and nothing else. It is assigned
# here, rather than by state.sh, because state.sh runs before the identity
# exists and this is where the identity is known; and the container's
# scope is built from the names state.sh uses rather than read through a
# data source, which would have the provider read the account's data plane,
# which has shared keys off.
locals {
  # state.sh's names: the account is named after the first subscription.
  state_resource_group = "arkwarden-import-tfstate"
  state_container      = "bootstrap"
  state_account        = substr("arkwardenimp${replace(var.subscription_id, "-", "")}", 0, 24)
  state_key            = "azure-bootstrap.tfstate"
}

resource "azurerm_role_assignment" "readonly_state" {
  count = var.slot == "" ? 1 : 0

  scope                = "/subscriptions/${var.subscription_id}/resourceGroups/${local.state_resource_group}/providers/Microsoft.Storage/storageAccounts/${local.state_account}/blobServices/default/containers/${local.state_container}"
  role_definition_name = "Storage Blob Data Reader"
  principal_id         = azurerm_user_assigned_identity.readonly.principal_id
  principal_type       = "ServicePrincipal"
  description          = "arkwarden-import sandbox: the graph-dogfood workflow reads the bootstrap's state."
}
