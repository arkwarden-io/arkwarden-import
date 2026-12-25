#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# Gives an import or a discover the resources a member told the control plane
# to ignore (the Ignore list step of action.yml): it asks arkwarden-import for
# the cloud accounts the run reads (--print-accounts, which lists nothing),
# reads their list (control-plane.sh ignored) and adds --ignore=<file> to the
# arguments the check of the import or the discover saved.
#
# Inputs, as variables: BINARY, DISCOVER (true for a discover), CONFIG, the
# configuration file, and what control-plane.sh ignored takes.
set -euo pipefail

# shellcheck source=action/output.sh
source "$(dirname "${BASH_SOURCE[0]}")/output.sh"

bin="${BINARY:-arkwarden-import}"
mode=import
if [[ "${DISCOVER-false}" == true ]]; then mode=discover; fi
saved="$RUNNER_TEMP/arkwarden-import-$mode-args"
accounts="$RUNNER_TEMP/arkwarden-import-accounts"
list="$RUNNER_TEMP/arkwarden-import-ignore.json"

args=()
while IFS= read -r -d '' arg; do args+=("$arg"); done < "$saved"

# The list's --ignore would take the place of the user's own, which would
# then be imported.
for arg in "${args[@]}"; do
  if [[ "$arg" == --ignore || "$arg" == --ignore=* ]]; then
    annotation error "args: --ignore doesn't go with control-plane-url, which gives the control plane's ignore list"
    exit 1
  fi
done
# So would it that of a configuration file, the config input's or one in args.
configs=("${CONFIG-}")
for arg in "${args[@]}"; do
  if [[ "$arg" == --config=* ]]; then configs+=("${arg#--config=}"); fi
done
for config in "${configs[@]}"; do
  if [[ -n "$config" && -f "$config" ]] && grep -Eq '(^|[{,])[[:space:]]*["'\'']?ignore["'\'']?[[:space:]]*:' "$config"; then
    annotation error "config: the ignore setting doesn't go with control-plane-url, which gives the control plane's ignore list"
    exit 1
  fi
done

# The accounts and the list are for this user alone.
umask 077
errors="$RUNNER_TEMP/arkwarden-import-accounts.log"
rm -f "$accounts" "$list" "$errors"

# What arkwarden-import logs comes from the cloud: no workflow commands.
commands_off
code=0
"$bin" "${args[@]:0:2}" --print-accounts "${args[@]:2}" > "$accounts" 2> "$errors" || code=$?
cat "$errors" >&2
commands_on
if [[ "$code" != 0 ]] && grep -q 'unknown flag: --print-accounts' "$errors"; then
  old="ignore list: this version of arkwarden-import can't read the ignored list (it has no --print-accounts): update the version the action installs (the version input), or the binary"
  if [[ "$mode" == discover ]]; then
    annotation warning "$old; discover goes on without the list"
    exit 0
  fi
  annotation error "$old; nothing is imported"
  exit "$code"
fi
if [[ "$code" != 0 ]]; then
  if [[ "$mode" == discover ]]; then
    annotation warning "ignore list: which cloud accounts the run reads can't be told (exit $code); discover goes on without the list"
    exit 0
  fi
  annotation error "ignore list: which cloud accounts the run reads can't be told (exit $code), so nothing is imported"
  exit "$code"
fi

bash "$(dirname "${BASH_SOURCE[0]}")/control-plane.sh" ignored "$accounts" "$list"
if [[ -f "$list" ]]; then
  printf '%s\0' "--ignore=$list" >> "$saved"
fi
