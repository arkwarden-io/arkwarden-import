#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# Checks that the commit a release is made from passed the checks a
# release depends on, before the release workflow tags it. The release
# workflow's own job runs only `go test ./...`; the race, e2e and lint jobs
# and the sandbox round trips run elsewhere:
#
#   - Tests and MegaLinter run on pull requests, so they are looked for on
#     the release commit and, where the commit is the merge of a pull
#     request, on the pull request's last commit. A passing run on either
#     counts.
#   - A passing Tests run isn't enough: a pull request runs a cloud's e2e
#     jobs only when it changes what that cloud's build reads, and the
#     workflow counts a skipped job as passed. So for each cloud, the
#     latest Tests run on the release commit or on the pull request's last
#     commit must have run that cloud's e2e jobs, and all of them must have
#     succeeded. A pull request that left a cloud alone doesn't qualify: run
#     Tests on main by hand (gh workflow run test.yml --ref main), which
#     runs every job.
#   - Release check, which builds a snapshot of the release as GoReleaser
#     would, is started by hand on main (a pull request runs it only when it
#     changes what the release builds from), so each workflow in
#     BY_HAND_CHECKS must have passed on the release commit itself. A tag is
#     made before GoReleaser runs, so a build it can't finish burns the
#     version.
#   - The sandbox round trips are started by hand too, so each workflow in
#     SANDBOX_CHECKS (one per cloud) must have imported the main estate with
#     both terraform and tofu on the release commit. The job's name says
#     which estate, engine and options a run had; only "round-trip (main,
#     <engine>)", the default options, counts, and for each engine the
#     latest run with that job. A run still waiting to start has no jobs, so
#     it says nothing yet.
#
# Apart from the sandboxes, the latest run of each workflow on a commit
# counts. Everywhere, a failed run that a later one passes is fine; a later
# failure is not. Runs still going count as not passed.
#
# Usage: release-gate.sh (with GH_TOKEN, GH_REPO and SHA set; gh and jq on
# PATH). PULL_REQUEST_CHECKS, BY_HAND_CHECKS and SANDBOX_CHECKS are
# newline-separated workflow names, and E2E_CLOUDS a newline-separated list
# of the clouds whose e2e jobs (named "e2e-<cloud> (...)" in Tests) must have
# run, defaulting to the ones below.
set -euo pipefail

repo=${GH_REPO:?}
sha=${SHA:?}
pull_request_checks=${PULL_REQUEST_CHECKS:-$'Tests\nMegaLinter'}
by_hand_checks=${BY_HAND_CHECKS:-'Release check'}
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

# e2e_jobs <runs>: the e2e jobs of the latest Tests run; nothing when there
# is no Tests run.
e2e_jobs() {
  local id
  id=$(run_ids "$1" Tests | tail -n 1)
  [ -n "$id" ] || return 0
  jobs "$id" | awk '/^e2e-/'
}

# e2e_state <table> <cloud>: "success" when the table has e2e jobs of the
# cloud and every one succeeded; otherwise what stopped it: "not run" for
# none, else the first conclusion that isn't success (a skipped job is
# "skipped").
e2e_state() {
  awk -F '\t' -v prefix="e2e-$2 (" '
    index($1, prefix) == 1 { n++; if ($2 != "success" && bad == "") bad = $2 }
    END { if (n == 0) print "not run"; else if (bad != "") print bad; else print "success" }' <<<"$1"
}

release_runs=$(runs "$sha")
at_release=$(conclusions "$release_runs")
head_runs=
head=$(gh api "repos/$repo/commits/$sha/pulls" \
  --jq '[.[] | select(.merged_at != null)][0].head.sha // empty')
at_head=
if [ -n "$head" ]; then
  head_runs=$(runs "$head")
  at_head=$(conclusions "$head_runs")
  echo "$sha is the merge of a pull request whose last commit is $head"
fi

while IFS= read -r workflow; do
  [ -n "$workflow" ] || continue
  release=$(conclusion "$at_release" "$workflow")
  pr=none
  [ -z "$head" ] || pr=$(conclusion "$at_head" "$workflow")
  echo "$workflow: $release on the release commit, $pr on the pull request"
  if [ "$release" != success ] && [ "$pr" != success ]; then
    fail "$workflow hasn't passed on $sha${head:+ or on the last commit of its pull request, $head}"
  fi
done <<<"$pull_request_checks"

jobs_at_release=$(e2e_jobs "$release_runs")
jobs_at_head=
[ -z "$head" ] || jobs_at_head=$(e2e_jobs "$head_runs")
while IFS= read -r cloud; do
  [ -n "$cloud" ] || continue
  release=$(e2e_state "$jobs_at_release" "$cloud")
  pr="not run"
  [ -z "$head" ] || pr=$(e2e_state "$jobs_at_head" "$cloud")
  echo "e2e-$cloud: $release on the release commit, $pr on the pull request"
  if [ "$release" != success ] && [ "$pr" != success ]; then
    fail "Tests hasn't run the e2e-$cloud jobs to success on $sha${head:+ or on the last commit of its pull request, $head}: run Tests on main (gh workflow run test.yml --ref main) before releasing"
  fi
done <<<"$e2e_clouds"

while IFS= read -r workflow; do
  [ -n "$workflow" ] || continue
  release=$(conclusion "$at_release" "$workflow")
  echo "$workflow: $release on the release commit"
  if [ "$release" != success ]; then
    fail "$workflow hasn't passed on $sha: run it on main (gh workflow run) before releasing"
  fi
done <<<"$by_hand_checks"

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
