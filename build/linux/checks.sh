#!/usr/bin/env bash
# Container entry point. The host supplies a tar archive of the test inputs.
set -euo pipefail

tar -xf -
mkdir -p /cache/media
ln -s /cache/media build-tools

pnpm --dir frontend install --frozen-lockfile --store-dir /cache/pnpm
pnpm --dir frontend run build
go vet ./...
go run honnef.co/go/tools/cmd/staticcheck@v0.8.2 ./...
target="linux-$(go env GOARCH)"
node build/release/media-tools.mjs prepare "$target"
export PATH="$PWD/build-tools/$target:$PATH"
xvfb-run -a go test -race ./...
