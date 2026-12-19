#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

if [[ "$(uname -s)" != Darwin ]]; then
    echo "Native organization grant checks require macOS" >&2
    exit 2
fi

check_root="${QUIETDESK_CHECK_BUILD_DIR:-$PWD/work/rwp48}"
mkdir -p "$check_root"
check_root="$(cd "$check_root" && pwd -P)"
export GOFLAGS="${GOFLAGS:-} -p=2"
CGO_ENABLED=0 go -C tailnet build -mod=readonly -tags ts_omit_logtail -o "$check_root/QuietDeskTailnet" .
swift_build=(swift build --jobs 2 --scratch-path "${QUIETDESK_ORGANIZATION_SWIFT_BUILD_DIR:-$check_root/swift}")
"${swift_build[@]}" --target QuietDeskCore
bin="$("${swift_build[@]}" --show-bin-path)"
swiftc -j 2 -parse-as-library -target "$(uname -m)-apple-macosx14.0" \
    -module-cache-path "$bin/ModuleCache" -I "$bin/Modules" \
    "$bin"/QuietDeskCore.build/*.swift.o \
    Sources/QuietDesk/{AppDataLocation,KeyStore,AccountKernelProcess,AccountCredentialTable,AccountHostAccess,ManagedHostAccess,AccountHostExchange,UnattendedPassword,HostScreenUnlocker,DiagnosticLog}.swift \
    AppChecks/AccountHostChecks.swift -o "$bin/AccountHostChecks"
mkdir -p "$check_root/tmp"
TMPDIR="$check_root/tmp" QUIETDESK_ACCOUNT_HELPER="$check_root/QuietDeskTailnet" QUIETDESK_ORGANIZATION_NATIVE="$bin/AccountHostChecks" \
    go -C server test ./e2e -run '^TestOrganization(Grant(Kernel|NativeLoopback)|Policy(Kernel)?)$' -count=1 -v
swiftc -j 2 -parse-as-library -target "$(uname -m)-apple-macosx14.0" \
    -module-cache-path "$bin/ModuleCache" -I "$bin/Modules" \
    "$bin"/QuietDeskCore.build/*.swift.o \
    Sources/QuietDesk/{OrganizationWatermark,RemoteFrameSnapshot}.swift \
    AppChecks/OrganizationWatermarkChecks.swift -o "$bin/OrganizationWatermarkChecks"
TMPDIR="$check_root/tmp" "$bin/OrganizationWatermarkChecks"
