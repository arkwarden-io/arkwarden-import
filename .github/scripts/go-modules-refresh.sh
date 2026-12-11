#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# go-modules-refresh.sh updates each direct module of go.mod to its newest
# release that is at least COOLDOWN_DAYS old (default 7), the cooldown
# .github/dependabot.yml gives Go modules, and tidies go.mod. It does what
# Dependabot's grouped Go update did before it outgrew a job's time limit.
# It keeps to a module's major version (the path names it), and leaves
# alone modules at a pseudo-version or a +incompatible release, and
# pre-releases, but for aztft and azlist, which it moves to the head of
# their main branch (they have no releases to follow). It prints a Markdown table of what it updated, and exits 3
# if it updated nothing. For those two, whose new commits nobody has
# released or tagged, it also writes to the file UPSTREAM_FILE (default none)
# a section with the upstream compare link and diffstat of the new commit
# range, and a request to read the diff before merging: the weekly pull
# request carries it, as a table of versions doesn't show what code a build
# takes in.
set -euo pipefail

cooldown=${COOLDOWN_DAYS:-7}
proxy=${GOPROXY_URL:-https://proxy.golang.org}
cutoff=$(date -u -d "-$cooldown days" +%s)

# escape writes a module path as the proxy wants it: an upper-case letter
# as ! and the letter in lower case.
escape() {
  sed -E 's/([A-Z])/!\L\1/g' <<<"$1"
}

# newer writes the releases of module newer than current, newest first.
newer() {
  local module=$1 current=$2
  curl -sSf --retry 3 "$proxy/$(escape "$module")/@v/list" |
    grep -E '^v[0-9]+\.[0-9]+\.[0-9]+$' |
    { cat; echo "$current"; } |
    sort -uVr |
    awk -v current="$current" '$0 == current { exit } { print }'
}

# released writes when release of module was published, in seconds.
released() {
  local time
  time=$(curl -sSf --retry 3 "$proxy/$(escape "$1")/@v/$2.info" | jq -r .Time)
  if [ -z "$time" ] || [ "$time" = null ]; then
    echo "no release time for $1@$2" >&2
    exit 1
  fi
  date -u -d "$time" +%s
}

# held are modules kept at their current release. The Resource Groups
# Tagging API client of v1.42.0 on speaks Smithy RPC v2 CBOR, which the
# Floci emulator of the e2e (2.5.0, the newest) answers with a 404, so the
# e2e can't read tags. Drop it once Floci serves CBOR.
held=" github.com/aws/aws-sdk-go-v2/service/resourcegroupstaggingapi "

# upstream_diff module from to writes the compare link and the diffstat of the
# commits from one pseudo-version of module (a GitHub repository) to another,
# read from the GitHub API (with GITHUB_TOKEN, if set), or says it couldn't.
upstream_diff() {
  local module=$1 from=${2##*-} to=${3##*-} repo=${1#github.com/} stat
  local -a auth=()
  [ -z "${GITHUB_TOKEN:-}" ] || auth=(-H "Authorization: Bearer $GITHUB_TOKEN")
  echo "#### \`$module\`"
  echo
  echo "https://github.com/$repo/compare/$from...$to"
  echo
  if stat=$(curl -sSf --retry 3 "${auth[@]}" "https://api.github.com/repos/$repo/compare/$from...$to" |
    jq -r '"\(.total_commits) commits, \(.files | length) files changed, +\(.files | map(.additions) | add // 0) -\(.files | map(.deletions) | add // 0)", (.files[:40][] | "- \(.filename) (+\(.additions) -\(.deletions))"), (if (.files | length) > 40 then "- and \((.files | length) - 40) more files" else empty end)'); then
    echo "\`\`\`text"
    echo "$stat"
    echo "\`\`\`"
  else
    echo "The diffstat couldn't be read from the GitHub API: open the compare link."
  fi
  echo
}

updated=()
upstream=()
while read -r module current; do
  if [[ "$held" == *" $module "* ]]; then
    continue
  fi
  if ! [[ "$current" =~ ^v[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
    continue
  fi
  releases=$(newer "$module" "$current")
  for release in $releases; do
    at=$(released "$module" "$release")
    if [ "$at" -le "$cutoff" ]; then
      updated+=("| \`$module\` | $current | $release |")
      go get "$module@$release" >/dev/null
      break
    fi
  done
done < <(go list -m -f '{{if not (or .Main .Indirect)}}{{.Path}} {{.Version}}{{end}}' all)

# aztft and azlist, which map and list Azure resources, have no release
# that follows their main branch (azlist has no tags, aztft's last is from
# 2022), so go.mod pins them at pseudo-versions of main, which the loop
# above leaves alone. Move each to main's head once its commit is at least
# COOLDOWN_DAYS old.
for module in github.com/magodo/aztft github.com/magodo/azlist; do
  current=$(go list -m -f '{{.Version}}' "$module")
  info=$(curl -sSf --retry 3 "$proxy/$(escape "$module")/@v/main.info")
  head=$(jq -r .Version <<<"$info")
  at=$(date -u -d "$(jq -r .Time <<<"$info")" +%s)
  if [ "$head" != "$current" ] && [ "$at" -le "$cutoff" ]; then
    updated+=("| \`$module\` | $current | $head |")
    go get "$module@$head" >/dev/null
    upstream+=("$(upstream_diff "$module" "$current" "$head")")
  fi
done

if [ ${#updated[@]} -eq 0 ]; then
  echo "Every direct module is at its newest release at least $cooldown days old." >&2
  exit 3
fi
go mod tidy
echo "| Module | From | To |"
echo "| --- | --- | --- |"
printf '%s\n' "${updated[@]}"

if [ ${#upstream[@]} -gt 0 ] && [ -n "${UPSTREAM_FILE:-}" ]; then
  {
    echo "### Upstream changes to read before merging"
    echo
    echo "These modules have no releases to follow, so the version above is a commit of the upstream's main branch. A build takes in whatever that range of commits changed: read the diff, not just the version, before merging this pull request."
    echo
    printf '%s\n' "${upstream[@]}"
  } > "$UPSTREAM_FILE"
fi
