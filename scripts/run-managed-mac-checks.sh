#!/bin/bash
set -euo pipefail

cd "$(dirname "$0")/.."
check_root="${QUIETDESK_CHECK_BUILD_DIR:-$PWD/work/managed-mac-checks}"
swift_build=(swift build --scratch-path "$check_root" --jobs "${QUIETDESK_SWIFT_JOBS:-2}")
"${swift_build[@]}" --product QuietDeskChecks
build_directory="$("${swift_build[@]}" --show-bin-path)"
swiftc -parse-as-library -target "$(uname -m)-apple-macosx14.0" -I "$build_directory/Modules" \
    "$build_directory"/QuietDeskCore.build/*.swift.o Sources/QuietDesk/HostScreenUnlocker.swift \
    Sources/QuietDesk/ManagedMacLifecycle.swift AppChecks/ManagedMacLifecycleChecks.swift \
    -o "$build_directory/ManagedMacLifecycleChecks"
"$build_directory/ManagedMacLifecycleChecks"
go -C account test -p 2 ./cmd/quietdesk-managed-mac
