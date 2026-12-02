#!/bin/bash
# Signs an instrumentation-only fixture with the isolated app's local development key.
set -euo pipefail
cd "$(dirname "$0")/.."

[[ $# == 2 && "$1" == emulator-* ]] || { echo "Usage: $0 emulator-PORT isolated-rwp37.apk" >&2; exit 2; }
serial="$1"
apk="$2"
sdk="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
android_work="${QUIETDESK_ANDROID_WORK_DIR:-$PWD/work/android-apk}"
test_work="$PWD/work/android-collaboration-checks"
tools="$(ls -1d "$sdk"/build-tools/* | sort -V | tail -n 1)"
platform="$(ls -1d "$sdk"/platforms/android-*/android.jar | sort -V | tail -n 1)"
target=local.quietdesk.mobile.rwp37
fixture=local.quietdesk.mobile.rwp37.checks
adb=("$sdk/platform-tools/adb" -s "$serial")
mkdir -p "$test_work/classes" "$test_work/dex"

if [[ "$("$tools/aapt2" dump packagename "$apk")" != "$target" ]]; then
    echo "Use a build with QUIETDESK_ANDROID_APPLICATION_ID=$target." >&2
    exit 2
fi
cat >"$test_work/AndroidManifest.xml" <<MANIFEST
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="$fixture">
    <uses-sdk android:minSdkVersion="29" android:targetSdkVersion="35"/>
    <application android:label="QuietDesk Collaboration Checks"/>
    <instrumentation android:name="local.quietdesk.mobile.session.AndroidCollaborationChecks" android:targetPackage="$target"/>
</manifest>
MANIFEST
javac -encoding UTF-8 --release 17 -cp "$platform:$android_work/classes" -d "$test_work/classes" AppChecks/AndroidCollaborationChecks.java
"$tools/d8" --min-api 29 --lib "$platform" --classpath "$android_work/classes" --output "$test_work/dex" \
    "$test_work/classes/local/quietdesk/mobile/session/"*.class
"$tools/aapt2" link -I "$platform" --manifest "$test_work/AndroidManifest.xml" -o "$test_work/unsigned.apk"
(cd "$test_work/dex" && zip -q "$test_work/unsigned.apk" classes.dex)
"$tools/zipalign" -f 4 "$test_work/unsigned.apk" "$test_work/aligned.apk"
QUIETDESK_ANDROID_KEYSTORE_PASS="${QUIETDESK_ANDROID_KEYSTORE_PASS:-quietdesk-local-dev}" "$tools/apksigner" sign \
    --ks "${QUIETDESK_ANDROID_KEYSTORE:-$android_work/local-build-debug.keystore}" \
    --ks-key-alias "${QUIETDESK_ANDROID_KEY_ALIAS:-quietdesk}" --ks-pass env:QUIETDESK_ANDROID_KEYSTORE_PASS \
    --out "$test_work/fixture.apk" "$test_work/aligned.apk"

"${adb[@]}" install -r "$apk"
"${adb[@]}" install -r "$test_work/fixture.apk"
"${adb[@]}" shell am instrument -w "$fixture/local.quietdesk.mobile.session.AndroidCollaborationChecks" | tee "$test_work/result.txt"
grep -q 'PASS Android MotionEvent collaboration checks' "$test_work/result.txt"
