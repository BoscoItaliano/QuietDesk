#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
scratch="${QUIETDESK_ASSIST_CHECK_DIR:-$PWD/work/temporary-assistance-checks}"
mkdir -p "$scratch"
scratch="$(cd "$scratch" && pwd)"
export CARGO_TARGET_DIR="${QUIETDESK_WINDOWS_TARGET_DIR:-$PWD/work/windows-build/target}"
mkdir -p "$CARGO_TARGET_DIR"
CARGO_TARGET_DIR="$(cd "$CARGO_TARGET_DIR" && pwd)"
export PATH="$(bash scripts/windows-cmake.sh):$PATH"
(cd windows && cargo test --locked -p quietdesk-core --test loopback temporary_assistance &&
    cargo build --locked -p quietdesk-probe)
swift_build=(swift build --scratch-path "${QUIETDESK_ASSIST_SWIFT_DIR:-$scratch/swift}")
"${swift_build[@]}" --target QuietDeskCore
swift_bin="$("${swift_build[@]}" --show-bin-path)"
swiftc -parse-as-library -target "$(uname -m)-apple-macosx14.0" -I "$swift_bin/Modules" \
    "$swift_bin"/QuietDeskCore.build/*.swift.o AppChecks/TemporaryAssistanceRelayChecks.swift -o "$scratch/TemporaryAssistanceRelayChecks"
(cd account && go test -c -o "$scratch/AssistGuestChecks" ./cmd/quietdesk-assist-guest)
export QUIETDESK_ASSIST_TEST_GUEST="$scratch/AssistGuestChecks"
export QUIETDESK_ASSIST_TEST_VIEWER="$scratch/TemporaryAssistanceRelayChecks"
export QUIETDESK_ASSIST_TEST_HOST="$CARGO_TARGET_DIR/debug/quietdesk-probe"
(cd server && go test ./e2e -run TemporaryAssist -v -count=1)
