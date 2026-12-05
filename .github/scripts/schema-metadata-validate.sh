#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# Checks the schema-metadata artifact before the job that holds a write
# token uses it, and prints on standard output the releases its files are
# of, as "aws 6.70.0, azurerm 4.1.0, google 7.0.0": what the pull request's
# title is made of. The artifact comes from jobs that ran the providers' own
# code and their dependencies, so nothing in it is taken as given:
#
#   - it holds nothing but a NOTICE and, under
#     internal/catalogue/schemameta, one <provider>.json.gz for each of aws,
#     azurerm and google: no other file, directory or link;
#   - each file is valid gzip, whose first line is the one the generator
#     writes, {"provider":"registry.terraform.io/hashicorp/<provider>",
#     "version":"<major>.<minor>.<patch>","resources":{, so that the release
#     is three numbers and nothing else, with no control character that
#     could split a line of the job's environment file.
#
# The NOTICE in the artifact is not used: the caller makes its own from the
# validated files (schema-metadata-notice.sh).
#
# Usage: schema-metadata-validate.sh <dir>
set -euo pipefail

dir=${1:?usage: $0 <dir>}
providers=(aws azurerm google)
metadata=internal/catalogue/schemameta

# fail <message...>: the message goes to standard error, which the caller
# sees; a name from the artifact is printed through %q, never raw, so that
# it can't start a workflow command.
fail() {
  printf '::error::%s\n' "$*" >&2
  exit 1
}

while IFS= read -r -d '' path; do
  rel=${path#"$dir"/}
  if [[ -L "$path" ]]; then
    fail "the artifact holds a link: $(printf '%q' "$rel")"
  elif [[ -d "$path" ]]; then
    case $rel in
      internal | internal/catalogue | "$metadata") ;;
      *) fail "the artifact holds an unexpected directory: $(printf '%q' "$rel")" ;;
    esac
  elif [[ -f "$path" ]]; then
    case $rel in
      NOTICE | "$metadata"/aws.json.gz | "$metadata"/azurerm.json.gz | "$metadata"/google.json.gz) ;;
      *) fail "the artifact holds an unexpected file: $(printf '%q' "$rel")" ;;
    esac
  else
    fail "the artifact holds something that is not a file: $(printf '%q' "$rel")"
  fi
done < <(find "$dir" -mindepth 1 -print0)

releases=
for provider in "${providers[@]}"; do
  file=$dir/$metadata/$provider.json.gz
  [[ -f "$file" ]] || fail "the artifact has no $metadata/$provider.json.gz"
  gzip -t -- "$file" 2>/dev/null || fail "$metadata/$provider.json.gz is not valid gzip"
  # sed reads to the end: head would stop gzip with SIGPIPE, which
  # pipefail reports.
  first=$(gzip -dc -- "$file" | sed -n '1p')
  pattern='^\{"provider":"registry\.terraform\.io/hashicorp/'$provider'","version":"([0-9]+\.[0-9]+\.[0-9]+)","resources":\{$'
  if ! [[ "$first" =~ $pattern ]]; then
    fail "the first line of $metadata/$provider.json.gz is not the generator's: $(printf '%q' "${first:0:120}")"
  fi
  releases+="$provider ${BASH_REMATCH[1]}, "
done
echo "${releases%, }"
