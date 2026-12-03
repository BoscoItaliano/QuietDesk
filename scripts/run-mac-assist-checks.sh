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
</dict></plist>
PLIST
export QUIETDESK_ASSIST_TEST_MAC="$app/Contents/MacOS/MacAssistanceChecks"
swiftc -j 2 -parse-as-library -target "$(uname -m)-apple-macosx14.0" -I "$bin/Modules" \
    "$bin"/QuietDeskCore.build/*.swift.o Sources/QuietDeskAssist/{GuestSession,GuestHelper,AssistBrand}.swift \
    AppChecks/MacAssistanceChecks.swift -o "$QUIETDESK_ASSIST_TEST_MAC"
codesign --force --sign - "$app"
export QUIETDESK_ASSIST_TEST_GUEST="$scratch/AssistGuestChecks"
export QUIETDESK_ASSIST_TEST_FRAME="$PWD/protocol/fixtures/rwp-01/swift.json"
go -C account test -p 2 -c -o "$QUIETDESK_ASSIST_TEST_GUEST" ./cmd/quietdesk-assist-guest
go -C server test -p 2 ./e2e -run TemporaryAssist -v -count=1
