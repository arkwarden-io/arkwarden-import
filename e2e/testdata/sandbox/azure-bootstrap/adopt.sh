#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only
#
# Imports what an earlier apply made into the current workspace's state,
# for a bootstrap whose state was lost (before state.sh it stayed in Cloud
# Shell's home directory). Give it the -var arguments terraform apply
# takes. It imports each resource that exists in Azure and the state
# lacks, and leaves the rest to the next apply, so running it again
# changes nothing. terraform plan, with the same arguments, should then
# change nothing, or only what the bootstrap gained since.
#
# Usage: ./adopt.sh -var subscription_id=<id> [-var slot=second -var first_readonly_principal_id=<id>] [-var location=<region>]
set -euo pipefail

vars=("$@")
sub="" slot="" first="" identity_rg=arkwarden-import-ci estate_rg=arkwarden-import-sandbox
for arg in "$@"; do
  case "$arg" in
    subscription_id=*) sub=${arg#*=} ;;
    slot=*) slot=${arg#*=} ;;
    first_readonly_principal_id=*) first=${arg#*=} ;;
    identity_resource_group=*) identity_rg=${arg#*=} ;;
    estate_resource_group=*) estate_rg=${arg#*=} ;;
  esac
done
[ -n "$sub" ] || { echo "usage: ./adopt.sh -var subscription_id=<id> [-var slot=second -var first_readonly_principal_id=<id>]" >&2; exit 2; }

if [ -z "$slot" ]; then
  lock_role="arkwarden-import sandbox lock operator"
else
  lock_role="arkwarden-import sandbox lock operator ($slot)"
fi
s=/subscriptions/$sub
identities=$s/resourceGroups/$identity_rg
estate=$s/resourceGroups/$estate_rg
mi=$identities/providers/Microsoft.ManagedIdentity/userAssignedIdentities
fixture=$mi/arkwarden-import-ci-fixture
readonly_id=$mi/arkwarden-import-ci-readonly

have=$(terraform state list 2>/dev/null || true)
adopt() {
  local addr=$1 id=$2
  if grep -qxF "$addr" <<<"$have"; then
    echo "in the state: $addr"
  elif [ -z "$id" ]; then
    echo "not in Azure, the apply creates it: $addr"
  else
    terraform import -input=false "${vars[@]}" "$addr" "$id"
  fi
}
# The Azure CLI prints IDs with "resourcegroups" in lower case, which the
# provider's import refuses: what follows prints the IDs it builds, in the
# provider's case, and compares Azure's scopes without case.
#
# exists prints id when Azure has the resource.
exists() { if az resource show --ids "$1" -o none 2>/dev/null; then echo "$1"; fi; }
group() { [ "$(az group exists --subscription "$sub" -n "${1##*/}")" = true ] && echo "$1" || true; }
principal() { az identity show --ids "$1" --query principalId -o tsv 2>/dev/null || true; }
# assignment prints the ID of principal's assignment of role at scope.
assignment() {
  [ -n "$1" ] || return 0
  local name
  name=$(az role assignment list --subscription "$sub" --assignee "$1" --scope "$2" --role "$3" \
    --query '[].[scope, name]' -o tsv 2>/dev/null |
    awk -F '\t' -v scope="$2" 'tolower($1) == tolower(scope) { print $2; exit }' || true)
  if [ -n "$name" ]; then echo "$2/providers/Microsoft.Authorization/roleAssignments/$name"; fi
}

fixture_principal=$(principal "$fixture")
readonly_principal=$(principal "$readonly_id")
lock_role_name=$(az role definition list --subscription "$sub" --custom-role-only true \
  --name "$lock_role" --scope "$estate" --query '[0].name' -o tsv 2>/dev/null || true)
lock_role_id=${lock_role_name:+$s/providers/Microsoft.Authorization/roleDefinitions/$lock_role_name}

adopt azurerm_resource_group.identities "$(group "$identities")"
adopt azurerm_resource_group.estate "$(group "$estate")"
adopt azurerm_user_assigned_identity.fixture "$(exists "$fixture")"
adopt azurerm_user_assigned_identity.readonly "$(exists "$readonly_id")"
adopt azurerm_federated_identity_credential.fixture "$(exists "$fixture/federatedIdentityCredentials/github-sandbox")"
adopt azurerm_federated_identity_credential.fixture_cleanup "$(exists "$fixture/federatedIdentityCredentials/github-sandbox-cleanup")"
adopt azurerm_federated_identity_credential.readonly "$(exists "$readonly_id/federatedIdentityCredentials/github-sandbox")"
adopt azurerm_role_assignment.fixture_contributor "$(assignment "$fixture_principal" "$estate" Contributor)"
adopt azurerm_role_definition.locks "${lock_role_id:+$lock_role_id|$estate}"
adopt azurerm_role_assignment.fixture_locks "$(assignment "$fixture_principal" "$estate" "$lock_role")"
adopt azurerm_role_assignment.fixture_access "$(assignment "$fixture_principal" "$estate" "User Access Administrator")"
adopt module.readonly.azurerm_role_assignment.reader "$(assignment "$readonly_principal" "$s" Reader)"
if [ -n "$first" ]; then
  adopt 'azurerm_role_assignment.first_readonly[0]' "$(assignment "$first" "$s" Reader)"
fi
