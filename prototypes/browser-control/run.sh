#!/usr/bin/env bash
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
root="$(cd "$here/../.." && pwd)"
scratch="$root/work/rwp59"
mkdir -p "$scratch"
export GOFLAGS="${GOFLAGS:--p=2}"
export NODE_PATH="${NODE_PATH:-$scratch/npm/node_modules}"
export PLAYWRIGHT_BROWSERS_PATH="${PLAYWRIGHT_BROWSERS_PATH:-$scratch/browsers}"
ffmpeg -hide_banner -loglevel error -f lavfi -i color=c=red:s=320x180:r=10 \
  -frames:v 1 -c:v libx264 -threads 1 -profile:v baseline -level:v 3.1 \
  -tune zerolatency -f h264 -y "$scratch/red.h264"
go -C "$here" build -mod=readonly -race -o "$scratch/fixture" .
node "$here/check.cjs" "$scratch/fixture" "$scratch/red.h264"
