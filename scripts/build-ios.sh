#!/bin/bash
# Builds QuietDesk for iOS/iPadOS (Simulator check and/or unsigned IPA release) with zero paid entitlements.
# Usage: ./scripts/build-ios.sh [all|ipa|simulator]
set -euo pipefail
cd "$(dirname "$0")/.."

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

if [[ "$mode" == "all" || "$mode" == "simulator" ]]; then
    QUIETDESK_IOS_BUILD_DIR="$derived" ./scripts/build-tailnet-mobile.sh ios-sim
    sim_tailnet_lib="$derived/tailnet/sim/libquietdesk_tailnet.a"
    xcodebuild -project ios/QuietDeskMobile.xcodeproj \
        -scheme QuietDeskMobile \
        -configuration Debug \
        -sdk iphonesimulator \
        -derivedDataPath "$derived/sim" \
        MARKETING_VERSION="$version" \
        CURRENT_PROJECT_VERSION="$build" \
        SWIFT_INCLUDE_PATHS="$PWD/ios/QuietDeskTailnet" \
        OTHER_LDFLAGS="\$(inherited) $sim_tailnet_lib -framework Security -framework CoreFoundation -lresolv" \
        CODE_SIGNING_ALLOWED=NO \
        CODE_SIGNING_REQUIRED=NO \
        CODE_SIGN_IDENTITY="" \
        build >/dev/null
    sim_app="$derived/sim/Build/Products/Debug-iphonesimulator/QuietDeskMobile.app"
    [[ -f "$sim_app/QuietDeskMobile" ]] || { echo "Simulator binary missing" >&2; exit 1; }
    plutil -lint "$sim_app/Info.plist" >/dev/null
    echo "iOS Simulator build verified: $sim_app"
fi

if [[ "$mode" == "all" || "$mode" == "ipa" ]]; then
    QUIETDESK_IOS_BUILD_DIR="$derived" ./scripts/build-tailnet-mobile.sh ios-device
    dev_tailnet_lib="$derived/tailnet/device/libquietdesk_tailnet.a"
    xcodebuild -project ios/QuietDeskMobile.xcodeproj \
        -scheme QuietDeskMobile \
        -configuration Release \
        -sdk iphoneos \
        -derivedDataPath "$derived/device" \
        ARCHS=arm64 \
        ONLY_ACTIVE_ARCH=NO \
        MARKETING_VERSION="$version" \
        CURRENT_PROJECT_VERSION="$build" \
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

    # Audit zero restricted/paid entitlements so free Apple ID sideloading (AltStore/SideStore/Sideloadly/TrollStore) works.
    entitlements="$(codesign -d --entitlements :- "$device_app" 2>/dev/null || true)"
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
fi
