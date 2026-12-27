#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# Works out the pull request the action opens (the Pull request details
# step of action.yml): its title, commit message and branch, its body, the
# a warning that the
# branch is overwritten, then the import report, then the drift report, then the diagram, if the action drew
# one, written to a file under $RUNNER_TEMP, and the paths it adds, the out
# directory and, with drift, the decisions file. It writes them to
# $GITHUB_OUTPUT as title, commit-message, branch, body-path and add-paths, for
# peter-evans/create-pull-request, and for commit.sh, which commits the
# same paths with the same message. It runs no git and needs no token, so
# action-test runs it on its own.
#
# With DISCOVER=true, which neither goes with an import nor drift, the pull
# request is the review of the selection file discover wrote: its body says
# what the file lists, and the one path it adds is the selection file, not
# the out directory, whose inventory the run saved for the control plane.
#
# Usage: IMPORT=true|false DRIFT=off|report|accept OUT=<dir>
#   [DISCOVER=true] [SELECTION=<selection file>]
#   [DRIFT_DECISIONS=<file>] [BRANCH=<branch>] [ENVIRONMENT=<env>]
#   [IMPORT_REPORT=<report.md>] [DRIFT_REPORT=<drift.md>]
#   [DIAGRAM_FILE=<diagram.md>]
#   pull-request-details.sh
set -euo pipefail

# shellcheck source=action/output.sh
source "$(dirname "${BASH_SOURCE[0]}")/output.sh"

# selection_table <file>: a Markdown table of the entries of the selection
# file by scope, how many it includes, excludes and marks new. It fails,
# printing nothing, without yq (mikefarah's) and jq, or for a file they
# can't read.
selection_table() {
  command -v jq > /dev/null 2>&1 || return 1
  yq --version 2> /dev/null | grep -q mikefarah || return 1
  yq -o=json '.resources // []' "$1" 2> /dev/null | jq -r '
    def count(f): map(select(f)) | length;
    def cell: gsub("[|`\\n\\r]"; "");
    group_by(.scope // "")
    | map({scope: ((.[0].scope // "") | cell), inc: count(.include == true), exc: count(.include != true), new: count(.new == true)})
    | "| Scope | Included | Excluded | New |", "| --- | ---: | ---: | ---: |",
      (.[] | "| \(if .scope == "" then "(none)" else .scope end) | \(.inc) | \(.exc) | \(.new) |"),
      "| **Total** | \(map(.inc) | add // 0) | \(map(.exc) | add // 0) | \(map(.new) | add // 0) |"'
}

# drift accept writes accepted changes into the code; drift report accepts
# nothing, and records the changes, in the decisions file and the report,
# for review.
case "${DISCOVER-}/$DRIFT/$IMPORT" in
  true/*)
    title="Review the resources arkwarden-import discovered"
    commit="chore: record the resources arkwarden-import discovered for review"
    branch=arkwarden-import/discover
    ;;
  */off/*)
    title="Import existing resources with arkwarden-import"
    commit="feat: import existing resources with arkwarden-import"
    branch=arkwarden-import/import
    ;;
  */accept/true)
    title="Accept cloud changes (drift) and import new resources"
    commit="fix: accept drift found by arkwarden-import"
    branch=arkwarden-import/import
    ;;
  */accept/*)
    title="Accept cloud changes (drift)"
    commit="fix: accept drift found by arkwarden-import"
    branch=arkwarden-import/drift
    ;;
  */report/true)
    title="Import new resources, and record cloud changes (drift) for review"
    commit="feat: import new resources and record drift found by arkwarden-import"
    branch=arkwarden-import/import
    ;;
  *)
    title="Record cloud changes (drift) for review"
    commit="chore: record drift found by arkwarden-import for review"
    branch=arkwarden-import/drift
    ;;
esac
# Drift checked as some environments, in a job per environment: each
# job's pull request is that environment's, on a branch of its own, so
# that the jobs of a matrix don't push to one branch.
if [[ "$DRIFT" != off && -n "${ENVIRONMENT-}" && "$ENVIRONMENT" != all ]]; then
  title="$title in $ENVIRONMENT"
  commit="$commit in $ENVIRONMENT"
  branch="$branch-${ENVIRONMENT//,/-}"
fi
if [[ -n "${BRANCH-}" ]]; then branch="$BRANCH"; fi
# The body is the import's report, then the drift report, but not through
# a symbolic link the repository commits (see unlinked in output.sh).
body="$RUNNER_TEMP/arkwarden-import-pull-request.md"
: > "$body"
for file in "${IMPORT_REPORT-}" "${DRIFT_REPORT-}"; do
  [[ -z "$file" ]] && continue
  if unlinked "$file"; then
    if [[ -s "$body" ]]; then printf '\n' >> "$body"; fi
    cat "$file" >> "$body"
  elif [[ -e "$file" || -L "$file" ]]; then
    annotation warning "$file isn't a regular file that no symbolic link leads to: leaving it out of the pull request"
  fi
done
# discover's body says what to do with the selection file it wrote, and counts
# the entries each scope has (a table), with yq (mikefarah's, which
# GitHub-hosted runners have) and jq; without them the table is left out.
selection="${SELECTION:-selection.yaml}"
if [[ "${DISCOVER-}" == true ]]; then
  if ! unlinked "$selection"; then
    annotation error "$selection isn't a regular file that no symbolic link leads to: discover wrote no selection file for the pull request to carry"
    exit 1
  fi
  name=${selection//\`/}
  {
    # shellcheck disable=SC2016  # the backticks are Markdown
    printf 'arkwarden-import discover listed the cloud into `%s`. Review it: set `include` on an entry to choose whether to import it, and remove `new: true` once you have decided on one. Import what it includes with `selection: %s`.\n' "$name" "$name"
    if table=$(selection_table "$selection"); then
      printf '\n%s\n' "$table"
    else
      annotation warning "$selection: no count of its entries, which needs yq (mikefarah's) and jq: leaving it out of the pull request" >&2
    fi
  } >> "$body"
fi
# The diagram is last, and left out of a body that it would make longer than
# GitHub allows (65536 characters); the job summary has it anyway.
if [[ -n "${DIAGRAM_FILE-}" ]]; then
  if ! unlinked "$DIAGRAM_FILE"; then
    annotation warning "$DIAGRAM_FILE isn't a regular file that no symbolic link leads to: leaving the diagram out of the pull request"
  elif (($(wc -c < "$body") + $(wc -c < "$DIAGRAM_FILE") + 1 > 65000)); then
    annotation warning "diagram: the pull request's body would be longer than GitHub allows with it: leaving it out (it is in the job summary)"
  else
    if [[ -s "$body" ]]; then printf '\n' >> "$body"; fi
    cat "$DIAGRAM_FILE" >> "$body"
  fi
fi
# The action force-pushes the branch, so the body says first that commits
# others push to it don't last.
if [[ -s "$body" ]]; then
  { printf '> %s\n\n' "Commits pushed to this branch are overwritten at the next run: merge it before then, or keep your changes on another branch."; cat "$body"; } > "$body.tmp"
  mv "$body.tmp" "$body"
fi
output title "$title"
output commit-message "$commit"
output branch "$branch"
output body-path "$body"
# The decisions file, wherever it is, is part of the change. A discover run
# adds only the selection file: out holds the inventory it saved for the
# control plane, which the repository doesn't keep.
if [[ "${DISCOVER-}" == true ]]; then
  paths=("$selection")
else
  paths=("$OUT")
  if [[ "$DRIFT" != off && -n "${DRIFT_DECISIONS-}" ]]; then paths+=("$DRIFT_DECISIONS"); fi
fi
multiline_output add-paths "${paths[@]}"
