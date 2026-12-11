# syntax=docker/dockerfile:1

# Copyright 2026 Gabriel Ignat
# SPDX-License-Identifier: AGPL-3.0-only

# The release image: arkwarden-import, pinned Terraform and OpenTofu binaries,
# and git, which Terraform needs to fetch registry modules hosted on GitHub.
# GoReleaser builds arkwarden-import and puts it in the build context under
# $TARGETPLATFORM/ (see .goreleaser.yaml); nothing is compiled here. There
# is one image per cloud, and the binary in the context is that cloud's
# build (-tags minimal,<cloud>): CLOUD, passed by .goreleaser.yaml, names it
# in a label.
#
# Terraform and OpenTofu come from their official images, pinned by tag and
# digest, so Dependabot proposes their new releases like any other image.
# Only their binaries (and Terraform's licence) are copied.

FROM hashicorp/terraform:1.17.2@sha256:6e9c1e647c31a960dc9b59e13272f9111d90010c10b717f77ffb324767660475 AS terraform

FROM ghcr.io/opentofu/opentofu:1.13.11-minimal@sha256:e7cb7de7e0da44750e7023987ce7a9792c32965a538d21427dce33015fdb607e AS tofu

# The working directory, owned by the image's non-root user.
FROM --platform=$BUILDPLATFORM alpine:3.25@sha256:69447917796609cfd4bc55d0e4989e311549510ca3c5ee4eb768e25dce5f78bc AS workdir
RUN mkdir /work

# Non-root, with CA certificates and git. The layers change least often
# first: the engines, then arkwarden-import itself.
FROM cgr.dev/chainguard/git:latest@sha256:88f5803af9ea9057f18cee601f3a6e11b66f0f3b455f0df791b46935ed8726c4
ARG TARGETPLATFORM
# aws, azure or google.
ARG CLOUD
LABEL io.github.arkwarden-io.arkwarden-import.cloud=$CLOUD
COPY --link --from=terraform /bin/terraform /usr/local/bin/terraform
COPY --link --from=terraform /usr/share/doc/terraform/LICENSE.txt /usr/share/doc/terraform/LICENSE.txt
COPY --link --from=tofu /usr/local/bin/tofu /usr/local/bin/tofu
COPY --link --chown=65532:65532 --from=workdir /work /work
COPY --link $TARGETPLATFORM/arkwarden-import /usr/local/bin/arkwarden-import
# arkwarden-import's licence, the NOTICE and licences of the MPL-2.0 and
# Apache-2.0 data it embeds, and the notices of the Go modules this cloud's
# build compiles in (.github/scripts/third-party-notices.sh).
COPY --link LICENSE NOTICE LICENSES/MPL-2.0.txt LICENSES/Apache-2.0.txt /usr/share/doc/arkwarden-import/
COPY --link third-party-notices/$CLOUD.txt /usr/share/doc/arkwarden-import/THIRD_PARTY_NOTICES.txt
# CHECKPOINT_DISABLE: Terraform doesn't call HashiCorp's version-check
# service on every run.
ENV HOME=/home/git \
    CHECKPOINT_DISABLE=1
USER 65532
WORKDIR /work
ENTRYPOINT ["/usr/local/bin/arkwarden-import"]
