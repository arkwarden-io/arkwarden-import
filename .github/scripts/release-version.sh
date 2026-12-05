#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# Checks, before the release workflow tags anything, that the version it was
# asked to release can be released from where it runs:
#
#   - the workflow runs on main, not on a branch's copy of it;
#   - the version looks like v1.2.3 or v1.2.3-rc.1;
#   - no tag of that name exists yet;
#   - the version is greater, by semantic versioning precedence, than every
#     v<major>.<minor>.<patch> tag the repository has, release candidates
#     included, so that a release never goes back to an earlier version or
#     inserts one beneath the latest.
#
# It fails closed: a tag list that can't be read, or a tag it can't compare,
# stops the release. The workflow runs it before the checks and again in the
# release job, right before the tag, where the reviewers' approval may have
# taken long enough for another release to land.
#
# Usage: release-version.sh (with VERSION, REF, GH_REPO and GH_TOKEN set; gh
# on PATH).
set -euo pipefail

version=${VERSION:?}
ref=${REF:?}
repo=${GH_REPO:?}

semver='^v([0-9]+)\.([0-9]+)\.([0-9]+)(-([0-9A-Za-z.]+))?$'

fail() {
  echo "::error::$*"
  exit 1
}

[[ "$ref" == refs/heads/main ]] || fail "releases are made from main, not $ref"
[[ "$version" =~ $semver ]] || fail "version must look like v1.2.3 or v1.2.3-rc.1, got '$version'"

# compare <a> <b>: prints -1, 0 or 1 as a is below, equal to or above b by
# semver precedence (build metadata isn't allowed, so there is none). Both
# are valid versions.
compare() {
  local a=$1 b=$2 ai bi i
  [[ "$a" =~ $semver ]]
  local -a an=("${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}")
  local apre=${BASH_REMATCH[5]}
  [[ "$b" =~ $semver ]]
  local -a bn=("${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}")
  local bpre=${BASH_REMATCH[5]}
  for i in 0 1 2; do
    ai=$((10#${an[i]}))
    bi=$((10#${bn[i]}))
    if ((ai != bi)); then
      ((ai < bi)) && echo -1 || echo 1
      return
    fi
  done
  # The same core: a release is above any of its prereleases.
  if [[ -z "$apre" && -z "$bpre" ]]; then echo 0; return; fi
  if [[ -z "$apre" ]]; then echo 1; return; fi
  if [[ -z "$bpre" ]]; then echo -1; return; fi
  local -a aid bid
  IFS=. read -r -a aid <<<"$apre"
  IFS=. read -r -a bid <<<"$bpre"
  local n=${#aid[@]}
  ((${#bid[@]} < n)) && n=${#bid[@]}
  for ((i = 0; i < n; i++)); do
    local x=${aid[i]} y=${bid[i]}
    if [[ "$x" == "$y" ]]; then continue; fi
    if [[ "$x" =~ ^[0-9]+$ && "$y" =~ ^[0-9]+$ ]]; then
      ((10#$x < 10#$y)) && echo -1 || echo 1
    elif [[ "$x" =~ ^[0-9]+$ ]]; then
      echo -1 # numeric identifiers are below alphanumeric ones
    elif [[ "$y" =~ ^[0-9]+$ ]]; then
      echo 1
    else
      [[ "$x" < "$y" ]] && echo -1 || echo 1
    fi
    return
  done
  # All shared identifiers equal: the longer list is the greater.
  if ((${#aid[@]} < ${#bid[@]})); then echo -1
  elif ((${#aid[@]} > ${#bid[@]})); then echo 1
  else echo 0; fi
}

refs=$(gh api --paginate "repos/$repo/git/matching-refs/tags/v" --jq '.[].ref') ||
  fail "could not list the tags of $repo"

while IFS= read -r tag; do
  [[ -n "$tag" ]] || continue
  tag=${tag#refs/tags/}
  # Tags that aren't versions of this kind (v1, v1.2, build metadata) don't
  # take part in the order.
  [[ "$tag" =~ $semver ]] || continue
  [[ "$tag" != "$version" ]] || fail "$version already exists as a tag; release the next version"
  [[ "$(compare "$version" "$tag")" == 1 ]] ||
    fail "$version is not greater than the existing tag $tag; release a version above every existing one"
done <<<"$refs"

echo "$version can be released from $ref"
