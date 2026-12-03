#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
root="${QUIETDESK_CHECK_BUILD_DIR:-$PWD/work/field-camera-assistance-checks}"
swift_build=(swift build --jobs 2 --scratch-path "$root")
"${swift_build[@]}" --target QuietDeskCore
bin="$("${swift_build[@]}" --show-bin-path)"
bundle="$root/FieldCameraAssistanceChecks.app"
mkdir -p "$bundle/Contents/MacOS"
cat > "$bundle/Contents/Info.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>test.quietdesk.rwp74</string>
<key>CFBundleExecutable</key><string>FieldCameraAssistanceChecks</string>
<key>CFBundlePackageType</key><string>APPL</string>
</dict></plist>
PLIST
swiftc -j 2 -parse-as-library -target "$(uname -m)-apple-macosx14.0" -I "$bin/Modules" \
    "$bin"/QuietDeskCore.build/*.swift.o Sources/QuietDesk/{FieldCameraViewer,MacCollaboration,MacHostSessionTools,MacPushToTalk,RemoteAudioStream}.swift \
    AppChecks/FieldCameraAssistanceChecks.swift -o "$bundle/Contents/MacOS/FieldCameraAssistanceChecks"
codesign --force --sign - "$bundle"
"$bundle/Contents/MacOS/FieldCameraAssistanceChecks"
