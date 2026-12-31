#!/usr/bin/env bash
# Run the Ubuntu Code checks locally without changing Docker contexts.
set -euo pipefail
cd "$(dirname "$0")/../.."

platform=${1:-linux/$(go env GOHOSTARCH)}
case "$platform" in
    linux/amd64|linux/arm64) ;;
    *) echo "Usage: $0 [linux/amd64|linux/arm64]" >&2; exit 2 ;;
esac
image="vidbutler-checks:${platform#linux/}"
go_version=$(awk '$1 == "go" {print $2; exit}' go.mod)
pnpm_version=$(node -p "require('./frontend/package.json').packageManager.split('@')[1]")

docker build --platform "$platform" --tag "$image" \
    --build-arg "GO_IMAGE=golang:${go_version}-bookworm" --build-arg "PNPM_VERSION=$pnpm_version" \
    --file build/linux/test.Dockerfile build/linux

# Include uncommitted changes without sharing .git or host build products.
COPYFILE_DISABLE=1 tar --exclude=.env --exclude=frontend/node_modules --exclude=frontend/dist \
    -cf - go.mod go.sum ./*.go frontend internal build/config.yml build/release |
    docker run --rm -i --platform "$platform" \
        --mount "type=volume,source=vidbutler-checks-${platform#linux/},target=/cache" "$image"
