#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."
check_root="${QUIETDESK_CHECK_BUILD_DIR:-$PWD/work/relay-client-checks}"
export CLANG_MODULE_CACHE_PATH="$check_root/ModuleCache"
export SWIFTPM_MODULECACHE_OVERRIDE="$CLANG_MODULE_CACHE_PATH"
export GOCACHE="${QUIETDESK_RELAY_GO_CACHE:-$PWD/work/relay-build/go-cache}"
mkdir -p "$CLANG_MODULE_CACHE_PATH" "$GOCACHE"
swift_build=(swift build --scratch-path "$check_root" --disable-sandbox --cache-path "$check_root/cache" \
    --config-path "$check_root/configuration" --security-path "$check_root/security")
"${swift_build[@]}" --target QuietDeskCore
build_directory="$("${swift_build[@]}" --show-bin-path)"
core_objects=("$build_directory"/QuietDeskCore.build/*.swift.o)
if [[ "${1:-}" == "--ticket" ]]; then
    fixture_directory="$(mktemp -d "$check_root/relay-ticket-fixture.XXXXXX")"
    fixture_directory="$(cd "$fixture_directory" && pwd)"
    swiftc -D RELAY_TICKET_CHECKS -parse-as-library -target "$(uname -m)-apple-macosx14.0" \
        -module-cache-path "$build_directory/ModuleCache" -I "$build_directory/Modules" \
        "${core_objects[@]}" AppChecks/RelayInteropChecks.swift AppChecks/RelayOpaqueProxy.swift AppChecks/RelayTicketChecks.swift \
        Sources/QuietDesk/AppDataLocation.swift Sources/QuietDesk/KeyStore.swift Sources/QuietDesk/AccountKernelProcess.swift \
        -o "$build_directory/RelayTicketChecks"
    go -C account test -mod=readonly -c -o "$fixture_directory/relay-ticket-signer" ./wire
    CGO_ENABLED=0 go -C tailnet build -mod=readonly -tags ts_omit_logtail -o "$fixture_directory/QuietDeskTailnet" .
    go -C server build -mod=readonly -o "$fixture_directory/quietdesk-server" ./cmd/quietdesk-server
    (cd relay && QUIETDESK_SWIFT_RELAY_FIXTURE_DIR="$fixture_directory" \
        go test -run '^TestSwiftTicketInteropFixture$' -count=1 -timeout=240s -v .) > "$fixture_directory/node.log" 2>&1 &
    fixture_pid=$!
    source scripts/mobile-account-fixture.sh
    cleanup_ticket_fixture() {
        stop_mobile_account_fixture
        touch "$fixture_directory/finish"
        wait "$fixture_pid" || true
        rm -f "$fixture_directory/tickets.json"
    }
    trap cleanup_ticket_fixture EXIT
    for ((attempt=0; attempt<200; attempt++)); do
        if [[ -f "$fixture_directory/ticket-fixture.json" ]]; then break; fi
        if ! kill -0 "$fixture_pid" 2>/dev/null; then cat "$fixture_directory/node.log"; exit 1; fi
        sleep 0.1
    done
    [[ -f "$fixture_directory/ticket-fixture.json" ]]
    export QUIETDESK_MOBILE_ACCOUNT_SERVER_BIN="$fixture_directory/quietdesk-server"
    start_mobile_account_fixture "$fixture_directory"
    "$build_directory/RelayTicketChecks" "$fixture_directory" "$fixture_directory/QuietDeskTailnet"
    touch "$fixture_directory/finish"
    wait "$fixture_pid"
    exit 0
fi

swiftc -parse-as-library -target "$(uname -m)-apple-macosx14.0" \
    -module-cache-path "$build_directory/ModuleCache" -I "$build_directory/Modules" \
    "${core_objects[@]}" AppChecks/RelayInteropChecks.swift AppChecks/RelayOpaqueProxy.swift -o "$build_directory/RelayInteropChecks"
if [[ "${1:-}" == "--build-only" ]]; then exit 0; fi
fixture_directory="$(mktemp -d "$check_root/relay-fixture.XXXXXX")"
fixture_directory="$(cd "$fixture_directory" && pwd)"
openssl req -x509 -newkey rsa:2048 -sha256 -nodes -days 1 -subj '/CN=QuietDesk alternate synthetic node' \
    -addext 'subjectAltName=IP:127.0.0.1' -addext 'extendedKeyUsage=serverAuth' \
    -keyout "$fixture_directory/alternate.key" -out "$fixture_directory/alternate.pem" > /dev/null 2> "$fixture_directory/openssl.log"
openssl x509 -in "$fixture_directory/alternate.pem" -outform DER -out "$fixture_directory/alternate.der"
blocked=0
private_port=0
ipv6_udp=0
if [[ "${1:-}" == "--udp-blocked" || "${1:-}" == "--mixed-blocked" ]]; then blocked=1; fi
if [[ "${1:-}" == "--ipv6-udp" ]]; then ipv6_udp=1; fi
if [[ "${1:-}" == "--private-udp-port" ]]; then private_port=1; fi
(cd relay && QUIETDESK_RELAY_FIXTURE_DIR="$fixture_directory" QUIETDESK_RELAY_FIXTURE_BLOCK_UDP="$blocked" QUIETDESK_RELAY_FIXTURE_PRIVATE_UDP_PORT="$private_port" QUIETDESK_RELAY_FIXTURE_IPV6_UDP="$ipv6_udp" go test -run '^TestNativeInteropFixture$' -count=1 -timeout=180s -v .) > "$fixture_directory/node.log" 2>&1 &
fixture_pid=$!
cleanup() { touch "$fixture_directory/finish"; wait "$fixture_pid" || true; }
trap cleanup EXIT
for ((attempt=0; attempt<200; attempt++)); do
    if [[ -f "$fixture_directory/fixture.json" ]]; then break; fi
    if ! kill -0 "$fixture_pid" 2>/dev/null; then cat "$fixture_directory/node.log"; exit 1; fi
    sleep 0.1
done
[[ -f "$fixture_directory/fixture.json" ]]
"$build_directory/RelayInteropChecks" "$fixture_directory" "${1:-}"
