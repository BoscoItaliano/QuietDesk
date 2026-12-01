#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

version="$(python3 -c 'import os, sys; sys.path.insert(0, "scripts"); from version import ROOT, configuration, parse_version; value = os.environ.get("QUIETDESK_VERSION") or configuration(ROOT)["version"]; parse_version(value); print(value)')"
revision="$(git rev-parse HEAD 2>/dev/null || true)"
destination="${QUIETDESK_SERVER_DIST_DIR:-$PWD/outputs/server}"
export GOCACHE="${GOCACHE:-$PWD/work/server-build/go-cache}"
mkdir -p "$destination" "$GOCACHE"

for arch in amd64 arm64; do
    CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go -C server build -mod=readonly -trimpath -buildvcs=false \
        -ldflags "-X main.version=$version -X main.revision=$revision" -o "$destination/quietdesk-server-linux-$arch" ./cmd/quietdesk-server
done
