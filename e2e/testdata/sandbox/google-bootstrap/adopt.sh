#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only
#
# Imports what an earlier apply made into the current workspace's state,
# for a bootstrap whose state was lost (before state.sh it stayed in Cloud
# Shell's home directory). Give it the -var arguments terraform apply
# takes. It imports each resource that exists in the project and the state
# lacks, and leaves the rest to the next apply, so running it again
# changes nothing. terraform plan, with the same arguments, should then
# change nothing, or only what the bootstrap gained since: the Graph
# state reader's service account and its grant on the state bucket, and
# the time_sleep, which can't be imported and is only a 90 second wait.
# Run it in this directory, in Cloud Shell, after ./state.sh, signed in as
# an Owner of the project.
#
# The import IDs are the ones the google provider documents for each
# resource: project services as project/service, the workload identity
# pool and its provider and the service accounts by their full names, the
# IAM members as the space-separated "<resource> <role> <member>" (with the
# condition's title last, for the one conditional binding), the custom role
# by its full name, and the deny policies as the URL-encoded parent and the
# policy's name.
#
# Usage: ./adopt.sh -var project_id=<id> [-var slot=second -var first_readonly_service_account=<email>] [-var deny_data_reads=false] [-var diagram_enabled=true]
set -euo pipefail

vars=("$@")
project="" first="" pool=arkwarden-import-github deny=true diagram=false diagram_pool=arkwarden-diagram-github
for arg in "$@"; do
  case "$arg" in
    project_id=*) project=${arg#*=} ;;
    first_readonly_service_account=*) first=${arg#*=} ;;
    pool_id=*) pool=${arg#*=} ;;
    deny_data_reads=*) deny=${arg#*=} ;;
    diagram_enabled=*) diagram=${arg#*=} ;;
    diagram_pool_id=*) diagram_pool=${arg#*=} ;;
  esac
done
[ -n "$project" ] || { echo "usage: ./adopt.sh -var project_id=<id> [-var slot=second -var first_readonly_service_account=<email>]" >&2; exit 2; }

# What the configuration says, which this script would otherwise repeat:
# the lists of services and roles, and the subjects the pools trust.
# (terraform console reads one line at a time.)
expression='jsonencode({foundation = local.foundation_services, services = local.services, fixture_roles = local.fixture_roles, function_roles = local.function_roles, diagram_roles = local.diagram_roles, subject = var.github_subject, cleanup_subject = var.github_cleanup_subject, diagram_subject = local.diagram_subject})'
cfg=$(terraform console "${vars[@]}" <<<"$expression" | jq -r fromjson)
list() { jq -r ".$1[]" <<<"$cfg"; }
field() { jq -r ".$1" <<<"$cfg"; }

number=$(gcloud projects describe "$project" --format 'value(projectNumber)')
policy=$(gcloud projects get-iam-policy "$project" --format json)
enabled=$(gcloud services list --enabled --project "$project" --format 'value(config.name)')
have=$(terraform state list 2>/dev/null || true)
adopt() {
  local addr=$1 id=$2
  if grep -qxF "$addr" <<<"$have"; then
    echo "in the state: $addr"
  elif [ -z "$id" ]; then
    echo "not in the project, the apply creates it: $addr"
  else
    terraform import -input=false "${vars[@]}" "$addr" "$id"
  fi
}

# Each prints the import ID when the project has the resource.
service() { if grep -qxF "$1" <<<"$enabled"; then echo "$project/$1"; fi; }
pool_id() {
  local state
  state=$(gcloud iam workload-identity-pools describe "$1" --project "$project" --location global --format 'value(state)' 2>/dev/null || true)
  if [ "$state" = ACTIVE ]; then echo "projects/$project/locations/global/workloadIdentityPools/$1"; fi
}
provider_id() {
  local state
  state=$(gcloud iam workload-identity-pools providers describe github-actions --workload-identity-pool "$1" --project "$project" --location global --format 'value(state)' 2>/dev/null || true)
  if [ "$state" = ACTIVE ]; then echo "projects/$project/locations/global/workloadIdentityPools/$1/providers/github-actions"; fi
}
account_id() {
  if gcloud iam service-accounts describe "$1@$project.iam.gserviceaccount.com" --project "$project" --format 'value(email)' >/dev/null 2>&1; then
    echo "projects/$project/serviceAccounts/$1@$project.iam.gserviceaccount.com"
  fi
}
# project_binding ROLE MEMBER [CONDITION_TITLE]: the binding the project's
# policy has, without a condition unless a title is given.
project_binding() {
  local role=$1 member=$2 title=${3:-}
  if jq -e --arg r "$role" --arg m "$member" --arg t "$title" \
    '.bindings // [] | any(.[]; .role == $r and ((.condition.title // "") == $t) and (.members | any(. == $m)))' <<<"$policy" >/dev/null; then
    echo "$project $role $member${title:+ $title}"
  fi
}
# account_binding SERVICE_ACCOUNT_NAME ROLE MEMBER: the binding the
# service account's own policy has.
account_binding() {
  local email=$1@$project.iam.gserviceaccount.com
  if gcloud iam service-accounts get-iam-policy "$email" --project "$project" --format json 2>/dev/null |
    jq -e --arg r "$2" --arg m "$3" '.bindings // [] | any(.[]; .role == $r and (.members | any(. == $m)))' >/dev/null; then
    echo "projects/$project/serviceAccounts/$email $2 $3"
  fi
}
deny_policy() {
  if [ -n "$(gcloud iam policies get "$1" --attachment-point "cloudresourcemanager.googleapis.com/projects/$project" --kind denypolicies --format 'value(name)' 2>/dev/null || true)" ]; then
    echo "cloudresourcemanager.googleapis.com%2Fprojects%2F$project/$1"
  fi
}

member() { echo "serviceAccount:$1@$project.iam.gserviceaccount.com"; }
principal() { echo "principal://iam.googleapis.com/projects/$number/locations/global/workloadIdentityPools/$1/subject/$2"; }

# The time_sleep can't be imported: the apply makes it again, and waits
# its 90 seconds, which changes nothing else.
while read -r svc <&3; do
  adopt "google_project_service.foundation[\"$svc\"]" "$(service "$svc")"
done 3< <(list foundation)
while read -r svc <&3; do
  adopt "google_project_service.enabled[\"$svc\"]" "$(service "$svc")"
done 3< <(list services)

adopt google_iam_workload_identity_pool.github "$(pool_id "$pool")"
adopt google_iam_workload_identity_pool_provider.github "$(provider_id "$pool")"
adopt google_service_account.fixture "$(account_id arkwarden-import-ci-fixture)"
adopt google_service_account.readonly "$(account_id arkwarden-import-ci-readonly)"
adopt google_service_account.function "$(account_id arkwarden-import-ci-function)"
while read -r role <&3; do
  adopt "google_project_iam_member.fixture[\"$role\"]" "$(project_binding "$role" "$(member arkwarden-import-ci-fixture)")"
done 3< <(list fixture_roles)
while read -r role <&3; do
  adopt "google_project_iam_member.function[\"$role\"]" "$(project_binding "$role" "$(member arkwarden-import-ci-function)")"
done 3< <(list function_roles)
adopt google_service_account_iam_member.fixture_function \
  "$(account_binding arkwarden-import-ci-function roles/iam.serviceAccountUser "$(member arkwarden-import-ci-fixture)")"
adopt google_service_account_iam_member.fixture_github \
  "$(account_binding arkwarden-import-ci-fixture roles/iam.workloadIdentityUser "$(principal "$pool" "$(field subject)")")"
adopt google_service_account_iam_member.fixture_cleanup_github \
  "$(account_binding arkwarden-import-ci-fixture roles/iam.workloadIdentityUser "$(principal "$pool" "$(field cleanup_subject)")")"
adopt google_service_account_iam_member.readonly_github \
  "$(account_binding arkwarden-import-ci-readonly roles/iam.workloadIdentityUser "$(principal "$pool" "$(field subject)")")"

# permissions/google's grants and, unless deny_data_reads is false, its
# deny policy.
for role in roles/viewer roles/iam.securityReviewer roles/cloudasset.viewer; do
  adopt "module.readonly.google_project_iam_member.readonly[\"$role\"]" "$(project_binding "$role" "$(member arkwarden-import-ci-readonly)")"
  if [ -n "$first" ]; then
    adopt "google_project_iam_member.first_readonly[\"$role\"]" "$(project_binding "$role" "serviceAccount:$first")"
  fi
done
if [ "$deny" != false ]; then
  adopt 'module.readonly.google_iam_deny_policy.data_reads[0]' "$(deny_policy arkwarden-import-deny-data-reads)"
  if [ -n "$first" ]; then
    adopt 'google_iam_deny_policy.first_readonly_data_reads[0]' "$(deny_policy arkwarden-import-deny-data-reads-first)"
  fi
fi

# ArkWarden Diagram's sandbox access, when the bootstrap has it.
if [ "$diagram" = true ]; then
  role_name=arkwardenDiagramServiceEnabler
  role_id=""
  deleted=$(gcloud iam roles describe "$role_name" --project "$project" --format 'value(deleted)' 2>/dev/null) || deleted=missing
  if [ "$deleted" != missing ] && [ "$deleted" != True ]; then
    role_id=projects/$project/roles/$role_name
  fi
  adopt 'google_project_iam_custom_role.diagram_service_enabler[0]' "$role_id"
  adopt 'google_iam_workload_identity_pool.diagram[0]' "$(pool_id "$diagram_pool")"
  adopt 'google_iam_workload_identity_pool_provider.diagram[0]' "$(provider_id "$diagram_pool")"
  adopt 'google_service_account.diagram[0]' "$(account_id arkwarden-diagram-ci-sandbox)"
  diagram_member=$(member arkwarden-diagram-ci-sandbox)
  adopt 'google_project_iam_member.diagram_service_enabler[0]' "$(project_binding "projects/$project/roles/$role_name" "$diagram_member")"
  while read -r role <&3; do
    adopt "google_project_iam_member.diagram[\"$role\"]" "$(project_binding "$role" "$diagram_member")"
  done 3< <(list diagram_roles)
  adopt 'google_project_iam_member.diagram_iam[0]' \
    "$(project_binding roles/resourcemanager.projectIamAdmin "$diagram_member" arkwarden-diagram-sandbox-grantable-roles)"
  adopt 'google_service_account_iam_member.diagram_github[0]' \
    "$(account_binding arkwarden-diagram-ci-sandbox roles/iam.workloadIdentityUser "$(principal "$diagram_pool" "$(field diagram_subject)")")"
fi
