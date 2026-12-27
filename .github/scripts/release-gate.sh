#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# Checks that the commit a release is made from passed the checks a
# release depends on, before the release workflow tags it. The release
# workflow's own job runs only `go test ./...`; the race, e2e and lint jobs
# and the sandbox round trips run elsewhere:
#
#   - Tests must have run in full on the release commit itself: go test, race
#     and every cloud's e2e jobs, all successful. A push to main and the
#     nightly run leave jobs out, and the workflow counts a skipped job as
#     passed, so start Tests on main by hand (gh workflow run test.yml --ref
#     main), which runs every job.
#   - Release check, which builds a snapshot of the release as GoReleaser
#     would, must have built every target on the release commit (by default
#     when started by hand). A tag is made before GoReleaser runs, so a build
#     it can't finish burns the version.
#   For both, the runs are read newest first: a run that leaves jobs out
#   neither counts nor hides an earlier one, and a run that hasn't passed
#   stops the release unless a later full run passed.
#   - MegaLinter runs on pull requests, so where the release commit has no
#     run of it and is the merge of a pull request, the pull request's last
#     commit counts. A run on the release commit always decides.
#   - The sandbox round trips are started by hand too, so each workflow in
#     SANDBOX_CHECKS (one per cloud) must have imported the main estate with
#     both terraform and tofu on the release commit. The job's name says
#     which estate, engine and options a run had; only "round-trip (main,
#     <engine>)", the default options, counts, and for each engine the
#     latest run with that job. A run still waiting to start has no jobs, so
#     it says nothing yet.
#
# Everywhere, a failed run that a later one passes is fine; a later failure
# is not. Runs still going count as not passed.
#
# Usage: release-gate.sh (with GH_TOKEN, GH_REPO and SHA set; gh and jq on
# PATH). PULL_REQUEST_CHECKS and SANDBOX_CHECKS are newline-separated workflow
# names, and E2E_CLOUDS a newline-separated list of the clouds whose e2e jobs
# (named "e2e-<cloud> (...)" in Tests) must have run, defaulting to the ones
# below.
set -euo pipefail

repo=${GH_REPO:?}
sha=${SHA:?}
pull_request_checks=${PULL_REQUEST_CHECKS:-'MegaLinter'}
sandbox_checks=${SANDBOX_CHECKS:-$'Sandbox (AWS)\nSandbox (Azure)\nSandbox (Google Cloud)'}
e2e_clouds=${E2E_CLOUDS:-$'aws\ngoogle\nazure'}

status=0
fail() {
  echo "::error::$*"
  status=1
}

# runs <sha>: "<workflow name><TAB><conclusion><TAB><created at><TAB><run id>"
# for every run on the commit, oldest first; "pending" for one still going.
runs() {
  gh api --paginate "repos/$repo/actions/runs?head_sha=$1&per_page=100" \
    --jq '.workflow_runs[] | [.name, (.conclusion // "pending"), .created_at, .id] | @tsv' |
    sort -t $'\t' -k3,3 -k4,4n
}

# conclusions <runs>: "<workflow name><TAB><conclusion>" for the latest run
# of each workflow.
conclusions() {
  awk -F '\t' 'NF { last[$1] = $2 } END { for (n in last) print n "\t" last[n] }' <<<"$1"
}

# conclusion <table> <workflow>: the conclusion of the workflow in table, or
# "none".
conclusion() {
  awk -F '\t' -v name="$2" '$1 == name { print $2; found = 1 } END { if (!found) print "none" }' <<<"$1"
}

# jobs <run id>: "<job name><TAB><conclusion>" for the jobs of the run.
jobs() {
  gh api --paginate "repos/$repo/actions/runs/$1/jobs?per_page=100" \
    --jq '.jobs[] | [.name, (.conclusion // "pending")] | @tsv'
}

# run_ids <runs> <workflow>: the IDs of the workflow's runs, oldest first.
run_ids() {
  awk -F '\t' -v name="$2" '$1 == name { print $4 }' <<<"$1"
}

# e2e_state <table> <cloud>: "success" when the table has e2e jobs of the
# cloud and every one succeeded; otherwise what stopped it: "not run" for
# none, else the first conclusion that isn't success (a skipped job is
# "skipped").
# shellcheck disable=SC2329 # called by name, through full_state
e2e_state() {
  awk -F '\t' -v prefix="e2e-$2 (" '
    index($1, prefix) == 1 { n++; if ($2 != "success" && bad == "") bad = $2 }
    END { if (n == 0) print "not run"; else if (bad != "") print bad; else print "success" }' <<<"$1"
}

# full_tests <jobs>: whether go test, race and every cloud's e2e jobs ran
# and succeeded.
# shellcheck disable=SC2329 # called by name, through full_state
full_tests() {
  local cloud
  grep -qx $'go test\tsuccess' <<<"$1" && grep -qx $'race\tsuccess' <<<"$1" || return 1
  while IFS= read -r cloud; do
    [ -z "$cloud" ] || [ "$(e2e_state "$1" "$cloud")" = success ] || return 1
  done <<<"$e2e_clouds"
}

# every_target <jobs>: whether Release check built every target (the job's
# name in release-check.yml says so).
# shellcheck disable=SC2329 # called by name, through full_state
every_target() {
  grep -qx $'snapshot (every target)\tsuccess' <<<"$1"
}

# full_state <workflow> <is full>: reading the release commit's runs of the
# workflow newest first, "success" at a successful run whose jobs <is full>
# accepts, the conclusion of a run that hasn't passed if one comes first, and
# "none" otherwise.
full_state() {
  local id result
  for id in $(run_ids "$release_runs" "$1" | tac); do
    result=$(awk -F '\t' -v id="$id" '$4 == id { print $2 }' <<<"$release_runs")
    if [ "$result" != success ]; then
      echo "$result"
      return
    fi
    if "$2" "$(jobs "$id")"; then
      echo success
      return
    fi
  done
  echo none
}

release_runs=$(runs "$sha")
at_release=$(conclusions "$release_runs")
at_head=
head=$(gh api "repos/$repo/commits/$sha/pulls" \
  --jq '[.[] | select(.merged_at != null)][0].head.sha // empty')
if [ -n "$head" ]; then
  at_head=$(conclusions "$(runs "$head")")
  echo "$sha is the merge of a pull request whose last commit is $head"
fi

while IFS= read -r workflow; do
  [ -n "$workflow" ] || continue
  release=$(conclusion "$at_release" "$workflow")
  pr=none
  [ -z "$head" ] || pr=$(conclusion "$at_head" "$workflow")
  echo "$workflow: $release on the release commit, $pr on the pull request"
  if [ "$release" != success ] && { [ "$release" != none ] || [ "$pr" != success ]; }; then
    fail "$workflow hasn't passed on $sha${head:+ or on the last commit of its pull request, $head}"
  fi
done <<<"$pull_request_checks"

release=$(full_state Tests full_tests)
echo "Tests, in full: $release on the release commit"
if [ "$release" != success ]; then
  fail "Tests hasn't passed in full (go test, race and every cloud's e2e jobs) on $sha: run it on main (gh workflow run test.yml --ref main) before releasing"
fi

release=$(full_state 'Release check' every_target)
echo "Release check, every target: $release on the release commit"
if [ "$release" != success ]; then
  fail "Release check hasn't built every target on $sha: run it on main (gh workflow run release-check.yml --ref main) before releasing"
fi

# The runs are read newest first, and only until both engines are found.
declare -A trip
while IFS= read -r workflow; do
  [ -n "$workflow" ] || continue
  trip=()
  for id in $(run_ids "$release_runs" "$workflow" | tac); do
    [ -z "${trip[terraform]:-}" ] || [ -z "${trip[tofu]:-}" ] || break
    run_jobs=$(jobs "$id")
    for engine in terraform tofu; do
      [ -z "${trip[$engine]:-}" ] || continue
      trip[$engine]=$(awk -F '\t' -v name="round-trip (main, $engine)" '$1 == name { print $2 }' <<<"$run_jobs")
    done
  done
  for engine in terraform tofu; do
    release=${trip[$engine]:-none}
    echo "$workflow, $engine: $release on the release commit"
    if [ "$release" != success ]; then
      fail "$workflow has no successful $engine round trip of the main estate on $sha: run it on main (gh workflow run '$workflow' --ref main -f estate=main -f engine=$engine) before releasing"
    fi
  done
done <<<"$sandbox_checks"

exit "$status"
