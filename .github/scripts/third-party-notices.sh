#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# Writes, for each cloud, the licence texts (and the NOTICE files) of the Go
# modules compiled into that cloud's build (-tags minimal,<cloud>), plus the
# Go standard library's licence, to <directory>/<cloud>.txt. The release
# workflow runs it in a read-only job, never in the job that holds the release
# credentials, and GoReleaser puts the file in each archive and image
# (.goreleaser.yaml): the MIT, BSD and Apache-2.0 licences of the modules ask
# that their notices travel with a binary.
#
# The modules are what the three targets' operating systems compile, read by
# go-licenses (pinned below); the script fails when a module the build
# compiles has no licence the tool found, or when a licence file is empty.
#
# Usage: third-party-notices.sh <directory> [cloud...] (from the repository's
# root, with go on PATH and the modules downloaded; the clouds default to
# aws, azure and google).
set -euo pipefail

go_licenses=github.com/google/go-licenses/v2@v2.0.1
main_module=github.com/arkwarden-io/arkwarden-import

out=${1:?usage: third-party-notices.sh <directory> [cloud...]}
shift
clouds=("$@")
[ ${#clouds[@]} -gt 0 ] || clouds=(aws azure google)

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir -p "$out"

# Built once, without GOOS: the reports below set it to read each target.
GOBIN="$work/bin" go install "$go_licenses"

# One tab-separated line per library: name, version, licence name, licence
# file.
printf '%s' '{{range .}}{{.Name}}{{"\t"}}{{.Version}}{{"\t"}}{{.LicenseName}}{{"\t"}}{{.LicensePath}}{{"\n"}}{{end}}' > "$work/template"

for cloud in "${clouds[@]}"; do
  : > "$work/libraries"
  : > "$work/modules"
  for goos in linux darwin windows; do
    GOOS=$goos GOFLAGS="${GOFLAGS:-} -tags=minimal,$cloud" \
      "$work/bin/go-licenses" report . --ignore "$main_module" --template "$work/template" \
      2> "$work/stderr" >> "$work/libraries" || { cat "$work/stderr" >&2; exit 1; }
    GOOS=$goos GOFLAGS="${GOFLAGS:-} -tags=minimal,$cloud" \
      go list -deps -f '{{with .Module}}{{.Path}}{{end}}' . >> "$work/modules"
  done
  sort -u -o "$work/libraries" "$work/libraries"
  sort -u "$work/modules" | grep -v -x -F "$main_module" > "$work/module-list"

  # Every module compiled in has a library whose name is the module or a
  # package in it.
  while IFS= read -r module; do
    if ! awk -F '\t' -v m="$module" '$1 == m || index($1, m "/") == 1 { found = 1 } END { exit !found }' "$work/libraries"; then
      echo "::error::$cloud: no licence found for the module $module" >&2
      exit 1
    fi
  done < "$work/module-list"

  file=$out/$cloud.txt
  {
    echo "Third-party notices for ArkWarden Import (the $cloud build)"
    echo
    echo "ArkWarden Import's own licence is in LICENSE. The Go modules compiled into"
    echo "this build, and the licences they are used under, follow, with the NOTICE"
    echo "file of each that has one."
    echo
    echo "================================================================================"
    echo "Go standard library (BSD-3-Clause)"
    echo "--------------------------------------------------------------------------------"
    cat "$(go env GOROOT)/LICENSE"
    while IFS=$'\t' read -r name version license path; do
      if [ -z "$path" ] || [ "$path" = Unknown ] || [ ! -s "$path" ]; then
        echo "::error::$cloud: $name has no licence file" >&2
        exit 1
      fi
      echo
      echo "================================================================================"
      echo "$name $version ($license)"
      echo "--------------------------------------------------------------------------------"
      cat "$path"
      for notice in "$(dirname "$path")"/NOTICE "$(dirname "$path")"/NOTICE.txt "$(dirname "$path")"/NOTICE.md; do
        [ -s "$notice" ] || continue
        echo
        echo "NOTICE of $name:"
        echo
        cat "$notice"
      done
    done < "$work/libraries"
  } > "$file"
  echo "$file: $(wc -l < "$work/libraries") libraries from $(wc -l < "$work/module-list") modules"
done
