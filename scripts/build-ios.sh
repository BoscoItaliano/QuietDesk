#!/bin/bash
# Builds QuietDesk for iOS/iPadOS (Simulator check and/or unsigned IPA release) with zero paid entitlements.
# Usage: ./scripts/build-ios.sh [all|ipa|simulator]
set -euo pipefail
cd "$(dirname "$0")/.."

python3 scripts/check-wire-registry.py

mode="${1:-all}"
if [[ "$mode" != "all" && "$mode" != "ipa" && "$mode" != "simulator" ]]; then
    echo "用法: ./scripts/build-ios.sh [all|ipa|simulator]" >&2
    exit 1
fi

if ! xcrun --sdk iphoneos --show-sdk-path >/dev/null 2>&1; then
    if [[ -d "/Applications/Xcode.app/Contents/Developer" ]]; then
        export DEVELOPER_DIR="/Applications/Xcode.app/Contents/Developer"
    else
        echo "未找到 iOS SDK（需要安装 Xcode.app）" >&2
        exit 1
    fi
fi

version="${QUIETDESK_VERSION:-$(python3 scripts/version.py current | sed -n '1p')}"
build="${QUIETDESK_BUILD_NUMBER:-$(python3 scripts/version.py current | sed -n '2p')}"
derived="${QUIETDESK_IOS_BUILD_DIR:-$PWD/work/ios-build}"
output="${QUIETDESK_IOS_DIST_DIR:-$PWD/outputs/ios}"
mkdir -p "$derived" "$output"

verify_broadcast_extension() {
    local app="$1" extension="$1/PlugIns/QuietDeskBroadcast.appex"
    [[ -f "$extension/QuietDeskBroadcast" ]] || { echo "ReplayKit broadcast extension missing" >&2; exit 1; }
    python3 - "$app/Info.plist" "$extension/Info.plist" <<'PYTHON'
import plistlib, sys

with open(sys.argv[1], "rb") as stream:
    app = plistlib.load(stream)
with open(sys.argv[2], "rb") as stream:
    extension = plistlib.load(stream)
if (
    extension["CFBundleIdentifier"] != app["CFBundleIdentifier"] + ".broadcast"
    or not extension.get("CFBundleName")
    or any(app[key] != extension[key] for key in ("CFBundleVersion", "CFBundleShortVersionString", "QuietDeskBroadcastGroup"))
    or extension["NSExtension"]["NSExtensionPointIdentifier"] != "com.apple.broadcast-services-upload"
    or extension["NSExtension"]["RPBroadcastProcessMode"] != "RPBroadcastProcessModeSampleBuffer"
):
    raise SystemExit("Invalid ReplayKit broadcast extension metadata")
PYTHON
}

if [[ "$mode" == "all" || "$mode" == "simulator" ]]; then
    QUIETDESK_IOS_BUILD_DIR="$derived" ./scripts/build-tailnet-mobile.sh ios-sim
    sim_tailnet_lib="$derived/tailnet/sim/libquietdesk_tailnet.a"
    xcodebuild -jobs 2 -project ios/QuietDeskMobile.xcodeproj \
        -scheme QuietDeskMobile \
        -configuration Debug \
        -sdk iphonesimulator \
        -destination 'generic/platform=iOS Simulator' \
        -derivedDataPath "$derived/sim" \
        MARKETING_VERSION="$version" \
        CURRENT_PROJECT_VERSION="$build" \
        QUIETDESK_ACCOUNT_SERVER="${QUIETDESK_ACCOUNT_SERVER:-}" \
        SWIFT_INCLUDE_PATHS="$PWD/ios/QuietDeskTailnet" \
        OTHER_LDFLAGS="\$(inherited) $sim_tailnet_lib -framework Security -framework CoreFoundation -lresolv" \
        CODE_SIGNING_ALLOWED=NO \
        CODE_SIGNING_REQUIRED=NO \
        CODE_SIGN_IDENTITY="" \
        build >/dev/null
    sim_app="$derived/sim/Build/Products/Debug-iphonesimulator/QuietDeskMobile.app"
    [[ -f "$sim_app/QuietDeskMobile" ]] || { echo "Simulator binary missing" >&2; exit 1; }
    plutil -lint "$sim_app/Info.plist" >/dev/null
    verify_broadcast_extension "$sim_app"
    echo "iOS Simulator build verified: $sim_app"
fi

if [[ "$mode" == "all" || "$mode" == "ipa" ]]; then
    QUIETDESK_IOS_BUILD_DIR="$derived" ./scripts/build-tailnet-mobile.sh ios-device
    dev_tailnet_lib="$derived/tailnet/device/libquietdesk_tailnet.a"
    xcodebuild -jobs 2 -project ios/QuietDeskMobile.xcodeproj \
        -scheme QuietDeskMobile \
        -configuration Release \
        -sdk iphoneos \
        -destination 'generic/platform=iOS' \
        -derivedDataPath "$derived/device" \
        ARCHS=arm64 \
        ONLY_ACTIVE_ARCH=NO \
        MARKETING_VERSION="$version" \
        CURRENT_PROJECT_VERSION="$build" \
        QUIETDESK_ACCOUNT_SERVER="${QUIETDESK_ACCOUNT_SERVER:-}" \
        SWIFT_INCLUDE_PATHS="$PWD/ios/QuietDeskTailnet" \
        OTHER_LDFLAGS="\$(inherited) $dev_tailnet_lib -framework Security -framework CoreFoundation -lresolv" \
        CODE_SIGNING_ALLOWED=NO \
        CODE_SIGNING_REQUIRED=NO \
        CODE_SIGN_IDENTITY="" \
        build >/dev/null

    device_app="$derived/device/Build/Products/Release-iphoneos/QuietDeskMobile.app"
    binary="$device_app/QuietDeskMobile"
    [[ -f "$binary" ]] || { echo "iOS device binary missing" >&2; exit 1; }
    [[ "$(xcrun lipo -archs "$binary")" == "arm64" ]] || { echo "Unexpected iOS archs" >&2; exit 1; }

    verify_broadcast_extension "$device_app"
    extension="$device_app/PlugIns/QuietDeskBroadcast.appex"
    [[ "$(xcrun lipo -archs "$extension/QuietDeskBroadcast")" == "arm64" ]] || { echo "Unexpected extension archs" >&2; exit 1; }

    # Audit zero restricted/paid entitlements so free Apple ID sideloading (AltStore/SideStore/Sideloadly/TrollStore) works.
    entitlements="$(
        codesign -d --entitlements :- "$device_app" 2>/dev/null || true
        codesign -d --entitlements :- "$extension" 2>/dev/null || true
    )"
    for forbidden in "com.apple.developer.networking.networkextension" \
                     "com.apple.developer.networking.multicast" \
                     "com.apple.security.application-groups" \
                     "aps-environment"; do
        if grep -Fq "$forbidden" <<< "$entitlements"; then
            echo "Forbidden restricted entitlement found in unsigned iOS app: $forbidden" >&2
            exit 1
        fi
    done

    cp Resources/Tailnet-Licenses.txt "$device_app/Tailnet-Licenses.txt"
    plutil -lint "$device_app/Info.plist" >/dev/null
    python3 - "$device_app/Info.plist" "Resources/update-feed.json" <<'PY'
import json, plistlib, sys
with open(sys.argv[1], "rb") as f:
    plist = plistlib.load(f)
with open(sys.argv[2], "r", encoding="utf-8") as f:
    feed = json.load(f)
if plist.get("QuietDeskUpdatePublicKeys") != feed.get("publicKeys"):
    raise SystemExit("iOS Info.plist QuietDeskUpdatePublicKeys out of sync with Resources/update-feed.json")
PY

    ipa="$output/QuietDesk-$version-iOS-unsigned.ipa"
    staging="$(mktemp -d "$derived/ipa-stage.XXXXXX")"
    trap 'rm -rf "$staging"' EXIT
    mkdir -p "$staging/Payload"
    cp -R "$device_app" "$staging/Payload/QuietDeskMobile.app"
    rm -f "$ipa"
    (cd "$staging" && zip -qry -X "$ipa" Payload)
    unzip -tq "$ipa" >/dev/null
    (
        cd "$output"
        shasum -a 256 "QuietDesk-$version-iOS-unsigned.ipa" | tee "SHA256SUMS-$version-iOS.txt"
    )

    if [[ -n "${QUIETDESK_UPDATE_SIGNING_KEY:-}" ]]; then
        repo="${QUIETDESK_REPOSITORY:-nXiaoK/QuietDesk}"
        rev="$(git rev-parse HEAD 2>/dev/null || true)"
        tool_scratch="$derived/update-tool"
        mkdir -p "$tool_scratch/ModuleCache"
        CLANG_MODULE_CACHE_PATH="$tool_scratch/ModuleCache" \
        SWIFTPM_MODULECACHE_OVERRIDE="$tool_scratch/ModuleCache" \
            swift run --scratch-path "$tool_scratch" --disable-sandbox QuietDeskUpdateTool sign-ios \
            --version "$version" \
            --build "$build" \
            --revision "$rev" \
            --tag "v$version" \
            --repository "$repo" \
            --ipa "$ipa" \
            --out "$output/QuietDesk-ios-update.json"
        CLANG_MODULE_CACHE_PATH="$tool_scratch/ModuleCache" \
        SWIFTPM_MODULECACHE_OVERRIDE="$tool_scratch/ModuleCache" \
            swift run --scratch-path "$tool_scratch" --disable-sandbox QuietDeskUpdateTool verify-ios \
            --version "$version" \
            --build "$build" \
            --revision "$rev" \
            --repository "$repo" \
            --ipa "$ipa" \
            --manifest "$output/QuietDesk-ios-update.json"
    fi
fi
