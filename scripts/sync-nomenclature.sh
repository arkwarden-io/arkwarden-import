#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# Vendors the naming rules of @arkwarden/nomenclature (Apache-2.0,
# https://github.com/arkwarden-io/arkwarden-nomenclature) at one release into
# internal/nomenclature/data: data/{azure,google,aws}/rules.json from the
# package's tarball on the npm registry, and SOURCE, which records the
# release, the tarball's sha256 and its sha512 integrity, which must equal the
# registry's dist.integrity before anything is unpacked, and each file's sha256,
# as the nomenclature package's test checks them. The generated Terraform and
# the runtime make no network call: the files are embedded in the binary.
#
# Usage: scripts/sync-nomenclature.sh <version>     (make nomenclature VERSION=<version>)
# NPM_REGISTRY names another registry, for a test.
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

registry=${NPM_REGISTRY:-https://registry.npmjs.org}
url=$registry/@arkwarden/nomenclature/-/nomenclature-$version.tgz
# Bounded, so that a stalled or endless answer fails rather than hangs or
# fills the disk: a release of the package is far below the size cap.
curl_opts=(-fsSL --connect-timeout 20 --max-time 300 --max-filesize 16777216)
curl "${curl_opts[@]}" -o "$work/package.tgz" "$url"

# The tarball must be the one the registry says it published: its dist.integrity
# (sha512, base64), which the registry serves apart from the tarball.
integrity=$(curl "${curl_opts[@]}" "$registry/@arkwarden/nomenclature/$version" | grep -o '"integrity":"sha512-[^"]*"' | head -n 1 | cut -d'"' -f4)
if [ -z "$integrity" ]; then
  echo "the registry gives no sha512 integrity for @arkwarden/nomenclature $version" >&2
  exit 1
fi
actual=sha512-$(openssl dgst -sha512 -binary "$work/package.tgz" | base64 | tr -d '\n')
if [ "$actual" != "$integrity" ]; then
  echo "$url does not match the registry's integrity: got $actual, want $integrity" >&2
  exit 1
fi
mkdir "$work/package"
# Only the files vendored, and each must be a regular file, not a link to
# another file of this machine, which cp would copy into the repository.
members=()
for cloud in azure google aws; do members+=("package/dist/data/$cloud/rules.json"); done
tar -xzf "$work/package.tgz" -C "$work/package" "${members[@]}" 2>/dev/null || {
  echo "$url has no data/{azure,google,aws}/rules.json" >&2
  exit 1
}
for cloud in azure google aws; do
  file=$work/package/package/dist/data/$cloud/rules.json
  if [ -L "$file" ] || ! [ -f "$file" ] || ! [ -s "$file" ]; then
    echo "$url has no regular data/$cloud/rules.json" >&2
    exit 1
  fi
done

{
  echo "# The release of @arkwarden/nomenclature the rules.json files here were copied from,"
  echo "# unchanged, by scripts/sync-nomenclature.sh, and the sha256 of each."
  echo "package=@arkwarden/nomenclature"
  echo "version=$version"
  echo "source=$url"
  echo "tarball=$(sha256sum "$work/package.tgz" | cut -d' ' -f1)"
  echo "integrity=$integrity"
} > "$work/SOURCE"

for cloud in azure google aws; do
  file=$work/package/package/dist/data/$cloud/rules.json
  mkdir -p "$dest/$cloud"
  cp "$file" "$dest/$cloud/rules.json"
  echo "$cloud=$(sha256sum "$file" | cut -d' ' -f1)" >> "$work/SOURCE"
done
cp "$work/SOURCE" "$dest/SOURCE"
echo "vendored @arkwarden/nomenclature $version into ${dest#"$root"/}"
