#!/usr/bin/env bash
# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# Writes the repository's NOTICE to standard output: arkwarden-import's licence,
# and for each provider's gzipped schema metadata in <dir>
# (<provider>.json.gz), the MPL-2.0 work it was read from, at the release
# the file records, and where that work's source is, as MPL-2.0 section 3.2
# asks of what is distributed. The schema-metadata workflows write it with
# the files, and a test of the schemameta package checks that it names the
# releases they record. It ends with OPA's capabilities file, which
# internal/engine/gate embeds under Apache-2.0, as section 4 of that licence
# asks, at the release internal/engine/gate/conftest_capabilities.go names
# (opaVersion), and the naming rules of @arkwarden/nomenclature that
# internal/nomenclature embeds under Apache-2.0.
#
# Usage: schema-metadata-notice.sh <dir>
set -euo pipefail

dir=${1:?usage: $0 <dir>}
capabilities=$(dirname "$0")/../../internal/engine/gate/conftest_capabilities.go
opa=$(sed -n 's/^const opaVersion = "\([^"]*\)"$/\1/p' "$capabilities")
if [[ -z "$opa" ]]; then
  echo "$capabilities names no opaVersion" >&2
  exit 1
fi

cat <<'EOF'
arkwarden-import
Copyright 2026 Gabriel Ignat

arkwarden-import is licensed under the GNU Affero General Public License,
version 3 only (AGPL-3.0-only): see LICENSE.

It embeds data read out of the following works, which are licensed under
the Mozilla Public License, version 2.0 (MPL-2.0): see LICENSES/MPL-2.0.txt
or https://mozilla.org/MPL/2.0/. The data is the arguments' defaults and
the constraints between them that each provider's resource schemas
declare, at the release named, and it stays under MPL-2.0; the rest of
arkwarden-import is a larger work under AGPL-3.0-only (MPL-2.0 section 3.3).
EOF
for path in "$dir"/*.json.gz; do
  provider=$(basename "$path" .json.gz)
  # sed reads to the end: head would stop gzip with SIGPIPE, which
  # pipefail reports.
  release=$(gzip -dc "$path" | sed -n '1s/.*"version":"\([^"]*\)".*/\1/p')
  echo
  echo "internal/catalogue/schemameta/$provider.json.gz"
  echo "  from terraform-provider-$provider $release, Copyright IBM Corp. and HashiCorp, Inc."
  echo "  source: https://github.com/hashicorp/terraform-provider-$provider/tree/v$release"
done
cat <<'EOF'

These files are the data's Source Code Form, one resource type to a line,
gzipped: `gzip -dc <file>` reads one. They are in arkwarden-import's source at
the same release, at the paths above.

It also embeds the following file of the Open Policy Agent (OPA), which is
licensed under the Apache License, version 2.0 (Apache-2.0): see
LICENSES/Apache-2.0.txt or https://www.apache.org/licenses/LICENSE-2.0.
It lists OPA's built-in functions, keywords and features, and arkwarden-import
gives conftest those of them it lets policies use; the file is unchanged
and stays under Apache-2.0.

internal/engine/gate/conftest_capabilities.json
EOF
echo "  from OPA $opa (capabilities/v$opa.json), Copyright The OPA Authors"
echo "  source: https://github.com/open-policy-agent/opa/blob/v$opa/capabilities/v$opa.json"
cat <<'EOF2'

It embeds the naming rules of @arkwarden/nomenclature, which are licensed
under the Apache License, version 2.0 (Apache-2.0): see
LICENSES/Apache-2.0.txt or https://www.apache.org/licenses/LICENSE-2.0.
The files are unchanged, and the release and the sha256 of each are in
internal/nomenclature/data/SOURCE; its generated rule sets contain
material from the third parties named in its NOTICE, which applies to the
files here:

internal/nomenclature/data/{azure,google,aws}/rules.json
  from @arkwarden/nomenclature, Copyright 2026 Gabriel Ignat
  source: https://github.com/arkwarden-io/arkwarden-nomenclature

  Microsoft Learn (CC BY 4.0), (c) Microsoft Corporation: the abbreviations,
  name lengths, character rules and uniqueness scopes in azure/rules.json
  come from "Abbreviation recommendations for Azure resources" and "Naming
  rules and restrictions for Azure resources",
  https://creativecommons.org/licenses/by/4.0/. They were parsed from the
  pages' Markdown source, keyed by Terraform resource type, reduced to plain
  text and, where the package says so, narrowed to one of the values a page
  states.
  Azure Verified Modules naming utility (MIT), (c) Microsoft Corporation:
  the character patterns in azure/rules.json, from
  https://github.com/Azure/terraform-azure-avm-utl-naming
  aztft (MPL-2.0): the Terraform to Azure resource type mapping behind
  azure/rules.json is read from https://github.com/magodo/aztft; none of its
  source is included.
  Google Cloud documentation (CC BY 4.0), (c) Google LLC: the abbreviations
  in google/rules.json come from the enterprise foundations blueprint's
  naming conventions and the Cloud Storage bucket naming page,
  https://creativecommons.org/licenses/by/4.0/. The naming table was
  transcribed and each row mapped to the Google API resources it names.
  Google API discovery documents (BSD-3-Clause), (c) 2011 Google Inc.: the
  name lengths, character rules and uniqueness scopes in google/rules.json
  come from https://github.com/googleapis/google-api-go-client; its licence
  text is in the NOTICE of @arkwarden/nomenclature.
  terraform-provider-google (MPL-2.0): the Terraform to Google API resource
  mapping behind google/rules.json is read from the *_meta.yaml files of
  https://github.com/hashicorp/terraform-provider-google; none of its source
  is included.
  AWS API models (Apache-2.0), Copyright Amazon.com, Inc. or its
  affiliates. All Rights Reserved.: the lengths and patterns in
  aws/rules.json come from https://github.com/aws/api-models-aws.
  Amazon S3 User Guide (CC BY-SA 4.0), (c) Amazon.com, Inc. or its
  affiliates: the S3 bucket name rule in aws/rules.json quotes "General
  purpose bucket naming rules" (three sentences, which remain under
  CC BY-SA 4.0,
  https://creativecommons.org/licenses/by-sa/4.0/):
  https://docs.aws.amazon.com/AmazonS3/latest/userguide/bucketnamingrules.html
  tflint-ruleset-aws (MPL-2.0): the Terraform argument to AWS API shape
  mapping behind aws/rules.json is read from
  https://github.com/terraform-linters/tflint-ruleset-aws; none of its source
  is included.
EOF2
