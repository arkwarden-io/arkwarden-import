#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# Checks clean-plan-rate.sh against a made-up report (testdata/clean-plan-rate;
# its numbers are not results): the record it prints, and the rate of that
# record, must be the committed ones. The fixture covers a root that plans
# clean, one with changes, one whose plan check was skipped, one that failed,
# two environments merged into one root, and merged roots where an
# environment wasn't planned: its skipped check is ignored by the others,
# but not by itself, and a merge of nothing but unplanned ones isn't clean.
set -euo pipefail

here=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
data=$here/testdata/clean-plan-rate
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

RECORD_DATE=2026-01-02 RECORD_COMMIT=abc123 "$here/clean-plan-rate.sh" record aws main "$data/out" > "$work/record.json"
diff -u "$data/record.json" "$work/record.json"
"$here/clean-plan-rate.sh" rate "$work/record.json" > "$work/rate.json"
diff -u "$data/rate.json" "$work/rate.json"
echo "clean-plan-rate.sh: ok"
