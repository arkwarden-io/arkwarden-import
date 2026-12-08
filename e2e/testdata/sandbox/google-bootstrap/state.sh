#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only
#
# Creates where the bootstrap keeps its state, and runs terraform init
# with it: a Cloud Storage bucket in the first sandbox project, named
# <project>-arkwarden-import-tfstate, with versioning on, uniform
# bucket-level access and public access prevention enforced, which the
# bootstrap doesn't manage. Both projects' workspaces share it, under the
# google-bootstrap prefix. Run it in this directory, in Cloud Shell, signed
# in as an Owner of the first project (an Owner of a project may use its
# buckets, so nothing is granted); the bootstrap itself gives the
# graph-dogfood workflow's service account read access to the bucket.
# Running it again changes nothing but the init.
#
# Usage: ./state.sh <first-project-id> [location]
set -euo pipefail

project=${1:?usage: ./state.sh <first-project-id> [location]}
location=${2:-europe-west2}
prefix=google-bootstrap
# Bucket names are global; main.tf (local.state_bucket) builds the same one.
bucket=$project-arkwarden-import-tfstate

if ! gcloud storage buckets describe "gs://$bucket" --project "$project" --format 'value(name)' >/dev/null 2>&1; then
  gcloud storage buckets create "gs://$bucket" --project "$project" --location "$location" \
    --uniform-bucket-level-access --public-access-prevention
fi
gcloud storage buckets update "gs://$bucket" --project "$project" --versioning

terraform init -reconfigure \
  -backend-config="bucket=$bucket" \
  -backend-config="prefix=$prefix"
