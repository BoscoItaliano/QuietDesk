#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
root="${QUIETDESK_CHECK_BUILD_DIR:-$PWD/work/field-camera-assistance-checks}"
mode="${1:-mac}"
case "$mode" in mac|android) ;; *) echo "Usage: $0 [mac|android]" >&2; exit 2 ;; esac
jobs="${QUIETDESK_FIELD_CAMERA_JOBS:-2}"
swift_build=(swift build --jobs "$jobs" --scratch-path "$root")
"${swift_build[@]}" --target QuietDeskCore
bin="$("${swift_build[@]}" --show-bin-path)"
fixture=FieldCameraAssistanceChecks
if [[ "$mode" == android ]]; then fixture=AndroidFieldCameraViewer; fi
bundle="$root/$fixture.app"
mkdir -p "$bundle/Contents/MacOS"
cat > "$bundle/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>CFBundleIdentifier</key><string>test.quietdesk.rwp74</string>
<key>CFBundleExecutable</key><string>$fixture</string>
<key>CFBundlePackageType</key><string>APPL</string>
</dict></plist>
PLIST
swiftc -j "$jobs" -parse-as-library -target "$(uname -m)-apple-macosx14.0" -I "$bin/Modules" \
    "$bin"/QuietDeskCore.build/*.swift.o Sources/QuietDesk/{FieldCameraViewer,MacCollaboration,MacHostSessionTools,MacPushToTalk,RemoteAudioStream}.swift \
    "AppChecks/$fixture.swift" -o "$bundle/Contents/MacOS/$fixture"
codesign --force --sign - "$bundle"
if [[ "$mode" == android ]]; then
    export GOMAXPROCS="$jobs"
    export QUIETDESK_FIELD_CAMERA_ANDROID_UI="$PWD/AppChecks/AndroidFieldCameraUI.py"
    export QUIETDESK_FIELD_CAMERA_MAC_VIEWER="$bundle/Contents/MacOS/$fixture"
    go -C server test -p "$jobs" ./e2e -run '^TestAndroidFieldCamera$' -count=1 -v
else
    "$bundle/Contents/MacOS/$fixture"
fi
