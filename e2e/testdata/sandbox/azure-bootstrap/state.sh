#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only
#
# Creates where the bootstrap keeps its state, and runs terraform init
# with it: a storage account in the first sandbox subscription, with
# versioning on and shared keys off, in a resource group of its own
# (arkwarden-import-tfstate) that the bootstrap doesn't manage. Both
# subscriptions' workspaces share it. Run it in this directory, in Cloud
# Shell, signed in as an Owner of the first subscription; it gives you
# Storage Blob Data Contributor on the account. The read-only identity's
# Storage Blob Data Reader on the container, which the graph-dogfood
# workflow reads the state with, is the bootstrap's (main.tf). Running it
# again changes nothing but the init.
#
# Usage: ./state.sh <first-subscription-id> [location]
set -euo pipefail

sub=${1:?usage: ./state.sh <first-subscription-id> [location]}
location=${2:-uksouth}
group=arkwarden-import-tfstate
container=bootstrap
# Storage account names are global: 3 to 24 lowercase letters and digits.
account=$(printf 'arkwardenimp%s' "${sub//-/}" | cut -c1-24)

az group create --subscription "$sub" --name "$group" --location "$location" \
  --tags project=arkwarden-import-sandbox -o none
if ! az storage account show --subscription "$sub" -g "$group" -n "$account" -o none 2>/dev/null; then
  az storage account create --subscription "$sub" -g "$group" -n "$account" -l "$location" \
    --sku Standard_LRS --kind StorageV2 --min-tls-version TLS1_2 \
    --allow-blob-public-access false --allow-shared-key-access false \
    --tags project=arkwarden-import-sandbox -o none
fi
az storage account blob-service-properties update --subscription "$sub" -g "$group" \
  --account-name "$account" --enable-versioning true -o none
account_id=$(az storage account show --subscription "$sub" -g "$group" -n "$account" --query id -o tsv)

me=$(az ad signed-in-user show --query id -o tsv)
role="Storage Blob Data Contributor"
if [ -z "$(az role assignment list --assignee "$me" --scope "$account_id" --role "$role" --query '[0].id' -o tsv)" ]; then
  az role assignment create --assignee-object-id "$me" --assignee-principal-type User \
    --role "$role" --scope "$account_id" -o none
  echo "Waiting a minute for the new role assignment to take effect."
  sleep 60
fi
az storage container create --account-name "$account" --name "$container" --auth-mode login -o none

terraform init -reconfigure \
  -backend-config="subscription_id=$sub" \
  -backend-config="resource_group_name=$group" \
  -backend-config="storage_account_name=$account" \
  -backend-config="container_name=$container" \
  -backend-config="key=azure-bootstrap.tfstate" \
  -backend-config="use_azuread_auth=true"
