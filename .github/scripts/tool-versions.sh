#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# Lists the tool versions the repository pins where no updater looks
# (Dependabot reads go.mod, the actions, the Dockerfile, the e2e compose
# file and docs/requirements.txt, but not a version in a run step, a
# script or a with: input) and that a newer release has passed. The weekly
# tool versions workflow opens an issue with the list.
#
# Each line of the output is a Markdown table row: the tool, the version
# pinned, the latest, and where it is pinned. Nothing is printed for a tool
# that is current. A tool whose latest version can't be looked up gets a
# row saying so, and the script still exits 0: it reports, it never fails
# a run.
#
# Usage: tool-versions.sh (from the repository's root, with gh, curl and
# jq on PATH, and GH_TOKEN for gh).
set -euo pipefail

# pinned <file> <sed -E script> [n]: the nth (default the first) version the
# script prints from the file.
pinned() {
  sed -nE "$2" "$1" | sed -n "${3:-1}p"
}

# after <file> <pattern> <sed -E script> [n]: pinned, in the lines just
# after the lines matching pattern, for the nth (default the first) match.
after() {
  grep -A4 -E "$2" "$1" | sed -nE "$3" | sed -n "${4:-1}p"
}

latest() {
  local kind=$1 source=$2
  case $kind in
    github) gh api "repos/$source/releases/latest" --jq .tag_name ;;
    goproxy) curl -sSfL --retry 3 "https://proxy.golang.org/$source/@latest" | jq -r .Version ;;
    npm) curl -sSfL --retry 3 "https://registry.npmjs.org/$source/latest" | jq -r .version ;;
    go) curl -sSfL --retry 3 'https://go.dev/dl/?mode=json' | jq -r '.[0].version' ;;
  esac
}

# check <tool> <pinned> <kind> <source> <where>
check() {
  local tool=$1 have=$2 kind=$3 source=$4 where=$5 want
  if [ -z "$have" ]; then
    echo "| $tool | not found | | \`$where\`: the pattern this script reads it with no longer matches |"
    return
  fi
  if ! want=$(latest "$kind" "$source" 2>/dev/null) || [ -z "$want" ] || [ "$want" = null ]; then
    echo "| $tool | $have | couldn't be looked up | \`$where\` |"
    return
  fi
  # Compare without the leading v (or go) the sources differ on.
  local h=${have#v} w=${want#v}
  h=${h#go} w=${w#go}
  if [ "$h" != "$w" ]; then
    echo "| $tool | $have | $want | \`$where\` |"
  fi
}

check GoReleaser "$(pinned .github/workflows/release.yml 's/^[[:space:]]*version: (v[0-9][^ ]*)$/\1/p')" \
  github goreleaser/goreleaser .github/workflows/release.yml
check "GoReleaser (release check)" "$(pinned .github/workflows/release-check.yml 's/^[[:space:]]*version: (v[0-9][^ ]*)$/\1/p' 1)" \
  github goreleaser/goreleaser .github/workflows/release-check.yml
check "GoReleaser (release check snapshot)" "$(pinned .github/workflows/release-check.yml 's/^[[:space:]]*version: (v[0-9][^ ]*)$/\1/p' 2)" \
  github goreleaser/goreleaser .github/workflows/release-check.yml
check cosign "$(pinned .github/workflows/release.yml 's/^[[:space:]]*cosign-release: (v[0-9][^ ]*)$/\1/p')" \
  github sigstore/cosign .github/workflows/release.yml
check "cosign (Action)" "$(pinned action.yml 's/^[[:space:]]*cosign-release: (v[0-9][^ ]*)$/\1/p')" \
  github sigstore/cosign action.yml
check conftest "$(after .github/workflows/test.yml 'name: Install conftest' 's/^[[:space:]]*VERSION: ([0-9][^ ]*)$/\1/p')" \
  github open-policy-agent/conftest .github/workflows/test.yml
check "conftest (end-to-end tests)" "$(after .github/workflows/test.yml 'name: Install conftest' 's/^[[:space:]]*VERSION: ([0-9][^ ]*)$/\1/p' 2)" \
  github open-policy-agent/conftest .github/workflows/test.yml
check TFLint "$(pinned .github/actions/setup-engines/action.yml 's/^[[:space:]]*tflint_version: (v?[0-9][^ ]*)$/\1/p')" \
  github terraform-linters/tflint .github/actions/setup-engines/action.yml
check Trivy "$(after .github/actions/setup-engines/action.yml 'aquasecurity/setup-trivy@' 's/^[[:space:]]*version: (v?[0-9][^ ]*)$/\1/p')" \
  github aquasecurity/trivy .github/actions/setup-engines/action.yml
check golangci-lint "$(pinned .mega-linter.yml 's/^[[:space:]]*golangci_lint_version=([0-9][^ ]*)$/\1/p')" \
  github golangci/golangci-lint .mega-linter.yml
check MegaLinter "$(pinned .github/workflows/megalinter.yml 's/^.*uses: docker:\/\/ghcr\.io\/oxsecurity\/megalinter-go@sha256:[0-9a-f]+ # (v[0-9][^ ]*)$/\1/p')" \
  github oxsecurity/megalinter .github/workflows/megalinter.yml
check govulncheck "$(pinned .github/scripts/govulncheck-gate.sh 's/^.*golang\.org\/x\/vuln\/cmd\/govulncheck@(v[0-9][^ ]*) .*$/\1/p')" \
  goproxy golang.org/x/vuln .github/scripts/govulncheck-gate.sh
check benchstat "$(pinned .github/workflows/remote.yml 's/^.*golang\.org\/x\/perf\/cmd\/benchstat@(v[0-9][^ ]*) .*$/\1/p')" \
  goproxy golang.org/x/perf .github/workflows/remote.yml
check markdownlint-cli2 "$(pinned scripts/fast-checks.sh 's/^MARKDOWNLINT_CLI2_VERSION=([0-9][^ ]*)$/\1/p')" \
  npm markdownlint-cli2 scripts/fast-checks.sh
check "Go toolchain" "$(pinned go.mod 's/^toolchain (go[0-9][^ ]*)$/\1/p')" \
  go go go.mod
check go-licenses "$(pinned .github/scripts/third-party-notices.sh 's/^go_licenses=github\.com\/google\/go-licenses\/v2@(v[0-9][^ ]*)$/\1/p')" \
  goproxy github.com/google/go-licenses/v2 .github/scripts/third-party-notices.sh
# Held by .github/dependabot.yml (the HashiCorp breach of 5 Dec 2026), which
# ignores both, so only this report shows a newer release.
check "Terraform (held)" "$(pinned Dockerfile 's/^FROM hashicorp\/terraform:([0-9][^@ ]*)@.*$/\1/p')" \
  github hashicorp/terraform Dockerfile
check "setup-terraform (held)" "$(pinned .github/actions/setup-engines/action.yml 's/^.*uses: hashicorp\/setup-terraform@[0-9a-f]+ # (v[0-9][^ ]*)$/\1/p')" \
  github hashicorp/setup-terraform .github/actions/setup-engines/action.yml

# The provider caps (internal/importer/provider_caps.json) wait for a
# provider release built with a terraform-plugin-sdk newer than the last one
# known to have the bug (sdk_affected_through). The row says to try the
# newest release; it reads that release's go.mod and nothing else.
while read -r source below affected; do
  repo="${source%/*}/terraform-provider-${source#*/}"
  where=internal/importer/provider_caps.json
  if ! tag=$(latest github "$repo" 2>/dev/null) || [ -z "$tag" ] || [ "$tag" = null ] ||
    ! mod=$(curl -sSfL --retry 3 "https://raw.githubusercontent.com/$repo/$tag/go.mod" 2>/dev/null) ||
    ! sdk=$(grep -oE 'terraform-plugin-sdk/v2 v[0-9][^ ]*' <<< "$mod" | tail -n 1) || [ -z "$sdk" ]; then
    echo "| $source cap (below $below) | SDK $affected | couldn't be looked up | \`$where\` |"
    continue
  fi
  sdk=${sdk##* }
  if [ "$sdk" != "$affected" ] && [ "$(printf '%s\n%s\n' "$affected" "$sdk" | sort -V | tail -n 1)" = "$sdk" ]; then
    echo "| $source cap (below $below) | SDK $affected | SDK $sdk in $tag: the cap may be liftable, test it | \`$where\` |"
  fi
done < <(jq -r 'to_entries[] | "\(.key) \(.value.below) \(.value.sdk_affected_through)"' internal/importer/provider_caps.json)
