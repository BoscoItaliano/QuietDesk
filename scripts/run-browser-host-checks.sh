#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
root="$PWD/work/rwp60"
mkdir -p "$root"
swift_build=(swift build --jobs 2 --scratch-path "$root/swift" --disable-sandbox)
"${swift_build[@]}" --product QuietDesk
build_directory="$("${swift_build[@]}" --show-bin-path)"
core_objects=("$build_directory"/QuietDeskCore.build/*.swift.o)
swiftc -j2 -parse-as-library -target "$(uname -m)-apple-macosx14.0" \
    -module-cache-path "$build_directory/ModuleCache" -I "$build_directory/Modules" \
    "${core_objects[@]}" Sources/QuietDesk/AppDataLocation.swift Sources/QuietDesk/KeyStore.swift \
    Sources/QuietDesk/AccountKernelProcess.swift Sources/QuietDesk/BrowserHostSession.swift Sources/QuietDesk/BrowserHostFiles.swift Sources/QuietDesk/BrowserHostCapture.swift \
    Sources/QuietDesk/Capture.swift Sources/QuietDesk/OrganizationWatermark.swift Sources/QuietDesk/CaptureLifecycle.swift Sources/QuietDesk/RemoteAudioStream.swift Sources/QuietDesk/InputSources.swift \
    Sources/QuietDesk/InputSourceContext.swift AppChecks/BrowserHostChecks.swift -o "$root/BrowserHostChecks"
GOFLAGS=-p=2 go -C tailnet build -mod=readonly -tags ts_omit_logtail -o "$root/QuietDeskTailnet" .
GOFLAGS=-p=2 go -C prototypes/browser-control build -mod=readonly -o "$root/turn-fixture" .
node scripts/browser-host-checks.cjs "$root"
RWP60_CHECK_ROOT="$root" GOFLAGS=-p=2 go -C server test -mod=readonly ./internal/server -run '^TestBrowserHostNativeFlow$' -count=1 -timeout=2m -v
