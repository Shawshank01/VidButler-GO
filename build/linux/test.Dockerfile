ARG GO_IMAGE=golang:bookworm
FROM ${GO_IMAGE} AS go
FROM node:24-bookworm-slim AS node
FROM ubuntu:24.04

# Keep native dependencies in sync with .github/workflows/ci.yml.
RUN apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends \
    ca-certificates curl git fonts-dejavu-core build-essential pkg-config libgtk-4-dev libwebkitgtk-6.0-dev unzip xvfb xauth patchelf \
    nasm xz-utils libass-dev libx264-dev libx265-dev libdav1d-dev libmp3lame-dev libopus-dev libvorbis-dev libvpx-dev zlib1g-dev libssl-dev \
    && rm -rf /var/lib/apt/lists/*

COPY --from=go /usr/local/go /usr/local/go
COPY --from=node /usr/local/bin/node /usr/local/bin/node
COPY --from=node /usr/local/lib/node_modules/npm /usr/local/lib/node_modules/npm
ARG PNPM_VERSION
RUN node /usr/local/lib/node_modules/npm/bin/npm-cli.js install -g "pnpm@${PNPM_VERSION}"

ENV PATH="/usr/local/go/bin:${PATH}" GOPATH=/cache/go GOCACHE=/cache/go-build
WORKDIR /work
COPY checks.sh /usr/local/bin/vidbutler-checks
ENTRYPOINT ["bash", "/usr/local/bin/vidbutler-checks"]
