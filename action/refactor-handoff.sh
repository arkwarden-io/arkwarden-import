#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# The opt-in hand-off from the import's pull request to the repository's
# ArkWarden Refactor workflow (the refactor-workflow and refactor-stage inputs
# of action.yml). It only dispatches another workflow of the same repository
# with workflow_dispatch; the import itself stays what it was, and nothing
# here reads or changes the cloud.
#
#   check     (the Check inputs step) refuses the inputs that don't make
#             sense: a workflow name that isn't a plain file name, a stage
#             that isn't known, or a hand-off without a pull request to hand
#             off.
#   dispatch  (the Hand off to ArkWarden Refactor step) runs
#             gh workflow run <workflow> --ref <default branch>
#               -f arkwarden_import_branch=<the pull request's branch>
#               -f arkwarden_import_pr=<its number>
#               -f arkwarden_stage=<stage>
#             and writes dispatched=true|false to $GITHUB_OUTPUT. It never
#             fails the run: the import and its pull request are already
#             made, so a dispatch that fails is a warning.
#
# Every value goes to gh as an argument of its own, never through eval or a
# shell string.
#
# Usage: REFACTOR_WORKFLOW=<file> [REFACTOR_STAGE=tidy] [PULL_REQUEST=true|false]
#   [DISCOVER=true|false] refactor-handoff.sh check
#        REFACTOR_WORKFLOW=<file> REFACTOR_STAGE=<stage> GH_TOKEN=<token>
#   PR_BRANCH=<branch> PR_NUMBER=<number> [DEFAULT_BRANCH=<branch>]
#   refactor-handoff.sh dispatch
set -euo pipefail

# shellcheck source=action/output.sh
source "$(dirname "${BASH_SOURCE[0]}")/output.sh"

# The stages Refactor's workflow takes (arkwarden_stage). Only tidy exists.
stages=(tidy)

# problem: prints why the inputs are refused, and returns 1; nothing, and 0,
# when they are fine, including when the hand-off is off.
problem() {
  local workflow=${REFACTOR_WORKFLOW-} stage=${REFACTOR_STAGE:-tidy} known=false s
  for s in "${stages[@]}"; do
    if [[ "$stage" == "$s" ]]; then known=true; fi
  done
  if [[ "$known" != true ]]; then
    echo "refactor-stage must be one of: ${stages[*]}; got '$stage'"
    return 1
  fi
  if [[ -z "$workflow" ]]; then
    return 0
  fi
  # A file name of this repository's .github/workflows, nothing more: no
  # path, no spaces, no shell metacharacters.
  if [[ ! "$workflow" =~ ^[A-Za-z0-9][A-Za-z0-9._-]*\.(yml|yaml)$ ]]; then
    echo "refactor-workflow must be the file name of a workflow in this repository, such as arkwarden-refactor.yml (letters, digits, . _ - only, ending in .yml or .yaml, no path), got '$workflow'"
    return 1
  fi
  if [[ "${PULL_REQUEST-}" != true ]]; then
    echo "refactor-workflow hands the pull request off to Refactor: set pull-request to true"
    return 1
  fi
  if [[ "${DISCOVER-}" == true ]]; then
    echo "refactor-workflow has no code to tidy in the selection file discover opens as a pull request: leave it empty"
    return 1
  fi
  return 0
}

check() {
  local why
  if ! why=$(problem); then
    annotation error "$why"
    exit 1
  fi
}

dispatch() {
  local why branch=${PR_BRANCH-} number=${PR_NUMBER-} default=${DEFAULT_BRANCH-}
  output dispatched false
  if [[ -z "${REFACTOR_WORKFLOW-}" ]]; then return 0; fi
  # Re-checked, so that the dispatch is as safe alone as after check.
  if ! why=$(PULL_REQUEST=true problem); then
    annotation warning "refactor hand-off skipped: $why"
    return 0
  fi
  if [[ ! "$number" =~ ^[0-9]+$ ]]; then
    annotation warning "refactor hand-off skipped: no pull request number to hand off, got '$number'"
    return 0
  fi
  if ! git check-ref-format --branch "$branch" > /dev/null 2>&1 || [[ "$branch" == -* ]]; then
    annotation warning "refactor hand-off skipped: '$branch' isn't a valid branch name"
    return 0
  fi
  if [[ -z "$default" ]]; then
    # Events such as schedule carry no repository in their payload.
    default=$(gh api "repos/${GITHUB_REPOSITORY:?}" --jq .default_branch 2> /dev/null || true)
  fi
  if [[ -z "$default" ]] || ! git check-ref-format --branch "$default" > /dev/null 2>&1 || [[ "$default" == -* ]]; then
    annotation warning "refactor hand-off skipped: couldn't find the repository's default branch"
    return 0
  fi
  local log="${RUNNER_TEMP:?}/arkwarden-refactor-dispatch.log"
  if gh workflow run "$REFACTOR_WORKFLOW" --repo "${GITHUB_REPOSITORY:?}" --ref "$default" \
    -f "arkwarden_import_branch=$branch" \
    -f "arkwarden_import_pr=$number" \
    -f "arkwarden_stage=${REFACTOR_STAGE:-tidy}" > "$log" 2>&1; then
    echo "::notice::refactor: dispatched $REFACTOR_WORKFLOW on $default for pull request #$number"
    output dispatched true
    return 0
  fi
  # What gh said, with no workflow commands taken from it.
  commands_off
  cat "$log"
  commands_on
  annotation warning "refactor: couldn't dispatch $REFACTOR_WORKFLOW (the import and its pull request are unaffected); the job needs actions: write, and the workflow must exist on $default with a workflow_dispatch trigger that takes arkwarden_import_branch, arkwarden_import_pr and arkwarden_stage"
}

case "${1-}" in
  check) check ;;
  dispatch) dispatch ;;
  *)
    echo "usage: refactor-handoff.sh check|dispatch" >&2
    exit 2
    ;;
esac
