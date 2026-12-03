#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
root="${QUIETDESK_SCREEN_WALL_CHECK_DIR:-$PWD/work/rwp73-build}"
swift build --scratch-path "$root" -j 2 --product QuietDesk
bin="$(swift build --scratch-path "$root" --show-bin-path)"
app="$root/ScreenWallChecks.app"
mkdir -p "$app/Contents/MacOS" "$root/fixture-home/Library"
cat > "$app/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>local.quietdesk.checks.screen-wall</string>
<key>CFBundleExecutable</key><string>ScreenWallChecks</string>
<key>CFBundleName</key><string>QuietDesk Synthetic Screen Wall Checks</string>
<key>CFBundlePackageType</key><string>APPL</string>
<key>LSBackgroundOnly</key><true/>
</dict></plist>
PLIST
swiftc -parse-as-library -target "$(uname -m)-apple-macosx14.0" -I "$bin/Modules" \
    "$bin"/QuietDesk.build/*.swift.o "$bin"/QuietDeskCore.build/*.swift.o \
    AppChecks/ScreenWallChecks.swift -o "$app/Contents/MacOS/ScreenWallChecks"
codesign --force --sign - "$app"
CFFIXED_USER_HOME="$root/fixture-home" "$app/Contents/MacOS/ScreenWallChecks"
