#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
scratch="${QUIETDESK_ASSIST_BUILD_DIR:-$PWD/work/mac-assist}"
mkdir -p "$scratch"
scratch="$(cd "$scratch" && pwd)"
swiftc -parse-as-library Sources/QuietDeskAssist/AssistBrand.swift AppChecks/BrandedAssistanceChecks.swift \
    -o "$scratch/BrandedAssistanceChecks"
"$scratch/BrandedAssistanceChecks" "$scratch/synthetic-brands"
swift_build=(swift build -j 2 --scratch-path "$scratch/swift")
"${swift_build[@]}" --target QuietDeskCore
bin="$("${swift_build[@]}" --show-bin-path)"
app="$scratch/MacAssistanceChecks.app"
mkdir -p "$app/Contents/MacOS"
cat > "$app/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>local.quietdesk.checks.mac-assist</string>
  <key>CFBundleName</key><string>QuietDesk Mac Assistance (Synthetic)</string>
  <key>CFBundleExecutable</key><string>MacAssistanceChecks</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>QuietDeskHostSDKVersion</key><integer>1</integer>
</dict></plist>
PLIST
export QUIETDESK_ASSIST_TEST_MAC="$app/Contents/MacOS/MacAssistanceChecks"
swiftc -j 2 -parse-as-library -target "$(uname -m)-apple-macosx14.0" -I "$bin/Modules" \
    "$bin"/QuietDeskCore.build/*.swift.o Sources/QuietDeskAssist/{GuestSession,GuestHelper,AssistBrand}.swift Sources/QuietDesk/ApprovedApplication.swift \
    Sources/QuietDeskAssistSDK/AssistanceHost.swift \
    AppChecks/MacAssistanceChecks.swift -o "$QUIETDESK_ASSIST_TEST_MAC"
codesign --force --sign - "$app"
"$QUIETDESK_ASSIST_TEST_MAC" host-sdk
"$QUIETDESK_ASSIST_TEST_MAC" scoped-approval "$scratch/synthetic-brands/alpha.invalid"
fixtures="$(mktemp -d "$scratch/approved-app.XXXXXX")"
trap 'rm -rf "$fixtures"' EXIT
mkdir -p "$fixtures"/{universal,changed,thin}
fixture="$fixtures/universal/QuietDesk Test App.app"
changed="$fixtures/changed/QuietDesk Test App.app"
thin="$fixtures/thin/QuietDesk Test App.app"
mkdir -p "$fixture/Contents/MacOS"
cat > "$fixture/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>local.quietdesk.checks.approved-app</string>
  <key>CFBundleName</key><string>QuietDesk Test App</string>
  <key>CFBundleExecutable</key><string>ApprovedAppFixture</string>
  <key>CFBundlePackageType</key><string>APPL</string>
</dict></plist>
PLIST
cp -R "$fixture" "$changed"
cp -R "$fixture" "$thin"
cat > "$fixtures/ApprovedAppFixture.swift" <<'SWIFT'
import AppKit
#if CHANGED_SLICE
print("Synthetic replacement slice")
#endif
DispatchQueue.main.asyncAfter(deadline: .now() + .seconds(20)) { NSApp.terminate(nil) }
NSApplication.shared.run()
SWIFT
native="$(uname -m)"
foreign=x86_64
if [[ "$native" == x86_64 ]]; then foreign=arm64; fi
swiftc -target "$native-apple-macosx14.0" "$fixtures/ApprovedAppFixture.swift" -o "$fixtures/native"
swiftc -target "$foreign-apple-macosx14.0" "$fixtures/ApprovedAppFixture.swift" -o "$fixtures/foreign"
swiftc -target "$foreign-apple-macosx14.0" -D CHANGED_SLICE "$fixtures/ApprovedAppFixture.swift" -o "$fixtures/foreign-changed"
executable=Contents/MacOS/ApprovedAppFixture
lipo -create "$fixtures/native" "$fixtures/foreign" -output "$fixture/$executable"
lipo -create "$fixtures/native" "$fixtures/foreign-changed" -output "$changed/$executable"
cp "$fixtures/native" "$thin/$executable"
codesign --force --sign - "$fixture"
codesign --force --sign - "$changed"
codesign --force --sign - "$thin"
cdhash() {
    codesign --display --arch "$1" --verbose=4 "$2" 2>&1 | awk -F= '$1 == "CDHash" { print $2 }'
}
native_hash="$(cdhash "$native" "$fixture")"
foreign_hash="$(cdhash "$foreign" "$fixture")"
[[ -n "$native_hash" && "$native_hash" == "$(cdhash "$native" "$changed")" ]]
[[ -n "$foreign_hash" && "$foreign_hash" != "$(cdhash "$foreign" "$changed")" ]]
export QUIETDESK_ASSIST_TEST_APPROVED_APP="$fixture"
"$QUIETDESK_ASSIST_TEST_MAC" approved-app "$fixture" "$changed" "$thin"
export QUIETDESK_ASSIST_TEST_GUEST="$scratch/AssistGuestChecks"
export QUIETDESK_ASSIST_TEST_FRAME="$PWD/protocol/fixtures/rwp-01/swift.json"
go -C account test -p 2 -c -o "$QUIETDESK_ASSIST_TEST_GUEST" ./cmd/quietdesk-assist-guest
go -C server test -p 2 ./e2e -run TemporaryAssist -v -count=1
