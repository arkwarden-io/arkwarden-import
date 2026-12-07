#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# The clean-plan rate: the share of the resources an import wrote whose
# root planned with no changes (see docs/clean-plan-rate.md).
#
#   clean-plan-rate.sh record <cloud> <estate> <dir>
#       Reads every _reports/report.json under <dir>, as a sandbox run
#       leaves them, and prints one run's record as JSON: the provider and
#       engine versions, how many resources the import wrote, and how many
#       of them are in a root whose G3 plan check passed. The date and
#       commit come from RECORD_DATE and RECORD_COMMIT, else today (UTC)
#       and GITHUB_SHA or HEAD. Exits 1, printing nothing, if there is no
#       report to read.
#   clean-plan-rate.sh rate <record.json>...
#       Reads records, as record prints them, and prints the rate for each
#       cloud and provider version: their resources added up, and the
#       engines, runs and newest run behind it.
set -euo pipefail

# What a resource counts as, per root. A root is clean if its G3 plan check
# ran, passed and wasn't skipped. A root merged into one its environments
# share is judged by the merged root's G3 checks of its own environment (the
# one whose root in the merge's roots has its path), or, if the report
# doesn't say which that is, of every environment the import planned: the
# G3 check an environment the import didn't have gets, skipped by design
# and listed in the merge's unplanned, is not held against the others. A
# merge with no such check, or whose root isn't in the report, is not clean.
# Resources of a root that failed (no "imported") count as nothing: they
# are in the left-out and failed numbers instead.
# shellcheck disable=SC2016 # a jq program, not shell
readonly record_filter='
  def g3: [(. // [])[] | select(.name | startswith("G3 plan"))];
  def clean: (g3 | length) > 0 and all(g3[]; .passed and ((.skipped // false) | not));
  def envof: .details[0]?;
  def mergeclean($d): . as $m
    | ([$m.roots[]? | select(.path == $d.path) | .env][0]) as $own
    | ($m.unplanned // []) as $unplanned
    | [ $m.checks | g3[]
        | select(if $own then envof == $own else (envof | IN($unplanned[])) | not end) ]
    | clean;
  . as $r
  | [ $r.directories[]
      | select((.imported | length) > 0)
      | . as $d
      | { imported: (.imported | length),
          clean: (if $d.merged_into
                  then any($r.merges[]?; .merged and .path == $d.merged_into and mergeclean($d))
                  else (.checks | clean) end) } ] as $roots
  | { provider: $r.provider, engine: $r.engine,
      imported: ([$roots[].imported] | add // 0),
      clean: ([$roots[] | select(.clean) | .imported] | add // 0),
      left_out: (($r.totals.left_out // 0) + ($r.totals.failed // 0)) }'

record() {
  local cloud=${1:?usage: $0 record <cloud> <estate> <dir>} estate=${2:?} dir=${3:?}
  local -a reports=()
  while IFS= read -r f; do
    reports+=("$f")
  done < <(find "$dir" -path '*/_reports/report.json' -type f | sort)
  if [ "${#reports[@]}" -eq 0 ]; then
    echo "no _reports/report.json under $dir" >&2
    return 1
  fi
  local date=${RECORD_DATE:-$(date -u +%F)}
  local commit=${RECORD_COMMIT:-${GITHUB_SHA:-$(git rev-parse HEAD)}}
  local f
  for f in "${reports[@]}"; do
    jq "$record_filter" "$f"
  done | jq -s --arg cloud "$cloud" --arg estate "$estate" --arg date "$date" --arg commit "$commit" '
    { schema_version: 1,
      cloud: $cloud,
      estate: $estate,
      provider: { source: .[0].provider.source, version: (.[0].provider.version // "") },
      engine: { name: .[0].engine.name, version: .[0].engine.version },
      resources_imported: (map(.imported) | add),
      resources_clean: (map(.clean) | add),
      resources_left_out: (map(.left_out) | add),
      date: $date,
      commit: $commit }'
}

rate() {
  [ "$#" -gt 0 ] || { echo "usage: $0 rate <record.json>..." >&2; return 2; }
  jq -s '
    { schema_version: 1,
      rates: ([ .[] | select(.resources_imported > 0) ]
        | group_by([.cloud, .provider.source, .provider.version])
        | map(. as $g
          | ($g | map(.resources_imported) | add) as $imported
          | ($g | map(.resources_clean) | add) as $clean
          | { cloud: $g[0].cloud,
              provider: $g[0].provider.source,
              provider_version: $g[0].provider.version,
              engines: ($g | map(.engine.name + " " + .engine.version) | unique),
              runs: ($g | length),
              resources_imported: $imported,
              resources_clean: $clean,
              clean_plan_rate: (($clean * 1000 / $imported) | round / 10),
              date: ($g | map(.date) | max),
              commit: ($g | sort_by(.date) | last | .commit) })) }' "$@"
}

case "${1:-}" in
  record) shift; record "$@" ;;
  rate) shift; rate "$@" ;;
  *) echo "usage: $0 record <cloud> <estate> <dir> | rate <record.json>..." >&2; exit 2 ;;
esac
