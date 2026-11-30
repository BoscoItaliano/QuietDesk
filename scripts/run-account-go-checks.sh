#!/bin/bash
set -euo pipefail

cd "$(dirname "$0")/.."
check_root="${QUIETDESK_CHECK_BUILD_DIR:-$PWD/work/account-go-checks}"
export GOCACHE="${GOCACHE:-$check_root/go-cache}"

for module in account server; do
    if [[ "$module" == server && ! -f server/go.mod ]]; then
        continue
    fi
    unformatted="$(gofmt -l "$module")"
    if [[ -n "$unformatted" ]]; then
        printf '%s\n' "$unformatted" >&2
        exit 1
    fi
    go -C "$module" vet ./...
    go -C "$module" test ./...
done
