#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# Times arkwarden-import on estates of the given sizes in the AWS emulator Floci,
# for docs/performance.md. For each size it starts a fresh Floci in Docker,
# seeds the estate (e2e/scale_aws_test.go), runs discover and import, and
# appends a JSON line a run to $SCALE_OUT/results.jsonl. It never runs in CI
# and never touches a real account: it only talks to localhost.
#
# Usage: scripts/scale-aws.sh SIZE...    such as: scripts/scale-aws.sh 1000 2500 5000
#
# Environment:
#   SCALE_OUT      directory for the results (default: ./scale-results)
#   SCALE_RUNS     runs for each size, comma-separated: discover, import,
#                  scoped (--services=sqs,sns), resume (default: discover,import)
#   SCALE_ARGS     extra flags for the import runs, such as --engine-parallelism=30
#   SCALE_LABEL    a label for the results, such as a commit or a tuning
#   SCALE_BIN      an arkwarden-import binary built with the aws tag (default: built here)
#   SCALE_NAME     name of the Floci container (default arkwarden-import-scale-floci-$$, so that
#                  two runs on one machine don't stop each other's emulator)
#   SCALE_PORT     host port for Floci (default: one Docker picks free for each start)
#   SCALE_WARM     0 skips the warm-up import that downloads the provider into
#                  the plugin cache (default 1; skip it once the cache is warm)
set -euo pipefail

if [ "$#" -eq 0 ]; then
  sed -n '/^# Usage/,/^$/p' "$0" | sed 's/^# \{0,1\}//' >&2
  exit 2
fi

root=$(cd "$(dirname "$0")/.." && pwd)
cd "$root"
out=${SCALE_OUT:-$PWD/scale-results}
want_port=${SCALE_PORT:-}
port=
name=${SCALE_NAME:-arkwarden-import-scale-floci-$$}
mkdir -p "$out"
out=$(cd "$out" && pwd)

# The image is the one the e2e tests use.
image=$(sed -n 's/^    image: \(floci\/floci:[^ ]*\)$/\1/p' e2e/compose.yaml | head -n 1)
[ -n "$image" ] || { echo "no floci image in e2e/compose.yaml" >&2; exit 1; }

bin=${SCALE_BIN:-}
if [ -z "$bin" ]; then
  bin=$out/arkwarden-import
  go build -tags minimal,aws -o "$bin" .
fi

stop() { docker rm -f "$name" >/dev/null 2>&1 || true; }
trap stop EXIT

# start_floci replaces the emulator with an empty one: it keeps everything
# in memory and can't hold two estates.
start_floci() {
  stop
  docker run -d --name "$name" -p "127.0.0.1:${want_port}:4566" \
    -e FLOCI_BASE_URL=https://sqs.us-east-1.floci.invalid "$image" >/dev/null
  # With no SCALE_PORT, Docker picks a free host port.
  port=$(docker port "$name" 4566/tcp | head -n 1 | sed "s/.*://")
  for _ in $(seq 60); do
    if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then return 0; fi
    sleep 1
  done
  echo "Floci did not start" >&2
  exit 1
}

run_size() { # run_size SIZE RUNS RESULTS
  start_floci
  AWS_ENDPOINT_URL="http://127.0.0.1:$port" \
    ARKWARDEN_IMPORT_SCALE_SIZE=$1 ARKWARDEN_IMPORT_SCALE_RUNS=$2 \
    ARKWARDEN_IMPORT_SCALE_BIN=$bin ARKWARDEN_IMPORT_SCALE_RESULTS=$3 \
    ARKWARDEN_IMPORT_SCALE_LABEL=${SCALE_LABEL:-} ARKWARDEN_IMPORT_SCALE_ARGS=${SCALE_ARGS:-} \
    go test -count=1 -tags e2e,scale,minimal,aws -run '^TestAWSScale$' -timeout 8h -v ./e2e/ \
    | tee "$out/size-$1.log" | grep -E '^(---|===|ok|FAIL|PASS)|scale_aws_test' || true
  docker stats --no-stream --format "Floci memory after $1 resources: {{.MemUsage}}" "$name"
}

# The first import downloads the AWS provider into the plugin cache, which
# would count as part of that run: do it on a small estate first.
if [ "${SCALE_WARM:-1}" != 0 ]; then
  echo "warm-up: downloading the provider into the plugin cache"
  run_size 20 import /dev/null
fi

for size in "$@"; do
  echo "size $size"
  run_size "$size" "${SCALE_RUNS:-discover,import}" "$out/results.jsonl"
done
echo "results: $out/results.jsonl"
