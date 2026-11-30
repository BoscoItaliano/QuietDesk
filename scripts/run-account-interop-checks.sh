#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

if [[ "$(uname -s)" != Darwin ]]; then
    echo "Swift and Rust native account interop requires macOS" >&2
    exit 2
fi

check_root="${QUIETDESK_CHECK_BUILD_DIR:-$PWD/work/account-interop-checks}"
export QUIETDESK_CHECK_BUILD_DIR="$check_root"
mkdir -p "$check_root"

if headscale="$(./scripts/run-account-headscale-checks.sh --prepare)"; then
    export QUIETDESK_HEADSCALE_BIN="$headscale"
    ./scripts/run-account-headscale-checks.sh --connectivity --grants --personal
    # The native suite also verifies account-synchronized access-key relay connections.
    QUIETDESK_ACCOUNT_INTEROP=1 ./scripts/run-account-app-checks.sh
else
    status=$?
    if [[ "$status" != 75 ]]; then exit "$status"; fi
    echo "SKIP real Headscale download unavailable; using fake Headscale policy/ownership checks"
    go -C server test -mod=readonly ./internal/lines -count=1 -v
    go -C server test -mod=readonly ./e2e -run '^TestPersonalSharedKeySignedKernels$' -count=1 -v
    QUIETDESK_ACCOUNT_INTEROP=1 QUIETDESK_ACCOUNT_SKIP_HEADSCALE=1 ./scripts/run-account-app-checks.sh
fi

./scripts/run-windows-interop-checks.sh --account-only
./scripts/run-mobile-interop-checks.sh --account-only
QUIETDESK_RELAY_QUOTA_INTEROP=1 ./scripts/run-relay-client-checks.sh --ticket
go -C server test -mod=readonly ./e2e -run '^TestPhaseTwoAutoSuspensionFromKernelProofs$' -count=1 -v
go -C server test -mod=readonly ./internal/server -run '^TestOpenRegistrationRejectsUnverifiedAndLimitsSameIP$' -count=1 -v
