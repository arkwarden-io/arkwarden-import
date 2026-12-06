#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# Vendors the naming rules of @arkwarden/nomenclature (Apache-2.0,
# https://github.com/arkwarden-io/arkwarden-nomenclature) at one release into
# internal/nomenclature/data: data/{azure,google,aws}/rules.json from the
# package's tarball on the npm registry, and SOURCE, which records the
# release, the tarball's sha256 and each file's, as the nomenclature package's
# test checks them. The generated Terraform and the runtime make no network
# call: the files are embedded in the binary.
#
# Usage: scripts/sync-nomenclature.sh <version>     (make nomenclature VERSION=<version>)
set -euo pipefail

version=${1:?usage: $0 <version>, such as 0.1.2}
if ! [[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
  echo "$version is not a release version" >&2
  exit 1
fi

root=$(git rev-parse --show-toplevel)
dest=$root/internal/nomenclature/data
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

url=https://registry.npmjs.org/@arkwarden/nomenclature/-/nomenclature-$version.tgz
curl -fsSL -o "$work/package.tgz" "$url"
mkdir "$work/package"
tar -xzf "$work/package.tgz" -C "$work/package"

{
  echo "# The release of @arkwarden/nomenclature the rules.json files here were copied from,"
  echo "# unchanged, by scripts/sync-nomenclature.sh, and the sha256 of each."
  echo "package=@arkwarden/nomenclature"
  echo "version=$version"
  echo "source=$url"
  echo "tarball=$(sha256sum "$work/package.tgz" | cut -d' ' -f1)"
} > "$work/SOURCE"

for cloud in azure google aws; do
  file=$work/package/package/dist/data/$cloud/rules.json
  [ -s "$file" ] || { echo "$url has no data/$cloud/rules.json" >&2; exit 1; }
  mkdir -p "$dest/$cloud"
  cp "$file" "$dest/$cloud/rules.json"
  echo "$cloud=$(sha256sum "$file" | cut -d' ' -f1)" >> "$work/SOURCE"
done
cp "$work/SOURCE" "$dest/SOURCE"
echo "vendored @arkwarden/nomenclature $version into ${dest#"$root"/}"
