#!/bin/bash
# Builds the Android Rust JNI library on macOS and runs bidirectional iOS + Android core interop checks
# against the real macOS QuietDeskCore host implementation.
set -euo pipefail

cd "$(dirname "$0")/.."
cmake_bin="$(bash scripts/windows-cmake.sh)"
export PATH="$cmake_bin:$PATH"
check_root="${QUIETDESK_CHECK_BUILD_DIR:-$PWD/work/mobile-interop-checks}"
export CLANG_MODULE_CACHE_PATH="$check_root/ModuleCache"
export SWIFTPM_MODULECACHE_OVERRIDE="$CLANG_MODULE_CACHE_PATH"
export CARGO_TARGET_DIR="${QUIETDESK_WINDOWS_TARGET_DIR:-$PWD/work/windows-build/target}"
mkdir -p "$CLANG_MODULE_CACHE_PATH" "$CARGO_TARGET_DIR"

(cd windows && cargo build --locked -p quietdesk-mobile-jni)
dylib="$CARGO_TARGET_DIR/debug/libquietdesk_mobile_jni.dylib"
[[ -f "$dylib" ]] || { echo "Missing $dylib" >&2; exit 1; }

swift_build=(swift build --scratch-path "$check_root" --disable-sandbox --cache-path "$check_root/cache" \
    --config-path "$check_root/configuration" --security-path "$check_root/security")
"${swift_build[@]}" --target QuietDeskCore
build_directory="$("${swift_build[@]}" --show-bin-path)"
core_objects=("$build_directory"/QuietDeskCore.build/*.swift.o)

swiftc -parse-as-library -target "$(uname -m)-apple-macosx14.0" \
    -module-cache-path "$build_directory/ModuleCache" -I "$build_directory/Modules" \
    "${core_objects[@]}" \
    ios/QuietDeskMobile/MobileCoreSession.swift \
    ios/QuietDeskMobile/MobileCredentialStore.swift \
    ios/QuietDeskMobile/MobileInputMapper.swift \
    ios/QuietDeskMobile/MobileVideoCanvasView.swift \
    ios/QuietDeskMobile/MobileViewerSession.swift \
    AppChecks/MobileInteropChecks.swift \
    -o "$build_directory/MobileInteropChecks"

"$build_directory/MobileInteropChecks" "$dylib"
