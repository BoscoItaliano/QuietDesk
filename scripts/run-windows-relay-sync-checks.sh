#!/bin/bash
# Opt-in native Windows relay-sync check in an isolated Wine desktop.
set -euo pipefail
cd "$(dirname "$0")/.."
./scripts/build-windows.sh --build-only
source scripts/windows-toolchain.sh

work_root="$(mktemp -d "$CARGO_TARGET_DIR/relay-sync.XXXXXXXX")"
trap 'rm -rf "$work_root"' EXIT
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C server test -mod=readonly -c -o "$work_root/relay-sync-fixture" ./e2e
stage=wine
image=quietdesk-wine-check:local
if [[ "$(docker version --format '{{.Server.Arch}}')" == arm64 ]]; then
    stage=qemu
    image=quietdesk-wine-qemu-check:local
fi
docker build --platform linux/amd64 --target "$stage" -t "$image" -f windows/wine-check.Dockerfile windows >/dev/null
docker run -i --rm --init --network none --platform linux/amd64 \
    -v "$CARGO_TARGET_DIR/x86_64-pc-windows-gnullvm/release:/app:ro" \
    -v "$work_root/relay-sync-fixture:/qa/relay-sync-fixture:ro" "$image" bash -s <<'CHECK'
set -euo pipefail
export LC_ALL=C.UTF-8 DISPLAY=:99 WINEDEBUG=-all
Xvfb :99 -screen 0 1280x800x24 -nolisten tcp >/dev/null 2>&1 &
sleep 2
timeout 120 wineboot -i >/dev/null 2>&1

scratch="$(mktemp -d)"
service=
check=
loader=
cleanup() {
    if [[ -n "$check" ]]; then kill "$check" 2>/dev/null || :; fi
    if [[ -n "$service" ]]; then kill "$service" 2>/dev/null || :; wait "$service" 2>/dev/null || :; fi
    if [[ -n "$loader" ]]; then mv "$loader.elf" "$loader"; fi
    rm -rf "$scratch"
}
trap cleanup EXIT
wine_command=(wine)
if [[ -x /usr/local/bin/quietdesk-qemu64 ]]; then
    loader=/usr/lib/wine/wine64
    mv "$loader" "$loader.elf"
    printf '%s\n' '#!/bin/sh' 'exec /usr/local/bin/quietdesk-qemu64 -0 /usr/lib/wine/wine64 /usr/lib/wine/wine64.elf "$@"' > "$loader"
    chmod +x "$loader"
    export WINELOADER="$loader" WINELOADERNOEXEC=1
    wine_command=("$loader")
fi

mkfifo "$scratch/service-stdin" "$scratch/check-stdin"
exec 8<>"$scratch/service-stdin" 9<>"$scratch/check-stdin"
password="$(od -An -tx1 -N24 /dev/urandom | tr -d ' \n')"
QUIETDESK_RELAY_SYNC_FIXTURE=1 /qa/relay-sync-fixture -test.run='^TestNativeRelaySyncFixture$' -test.timeout=0 \
    <"$scratch/service-stdin" >"$scratch/service-events" 8>&- 9>&- &
service=$!
printf '{"password":"%s"}\n' "$password" >&8
manifest=
for tick in {1..30}; do
    IFS= read -r manifest <"$scratch/service-events" && break
    kill -0 "$service" 2>/dev/null || break
    sleep 1
done
[[ "$manifest" == *'"type":"ready"'* ]] || { echo 'FAIL relay sync fixture readiness' >&2; exit 1; }

timeout 130 "${wine_command[@]}" /app/quietdesk-wincheck.exe relay-sync \
    <"$scratch/check-stdin" >"$scratch/check-events" 2>&1 8>&- 9>&- &
check=$!
printf '%s\n' "$manifest" "$password" >&9
unset manifest password
for tick in {1..110}; do
    if grep -Fq 'READY relay sync withdrawal' "$scratch/check-events"; then break; fi
    kill -0 "$check" 2>/dev/null || break
    sleep 1
done
if grep -Fq 'READY relay sync withdrawal' "$scratch/check-events"; then
    printf '{"op":"delete"}\n' >&8
    confirmation=failed
    for tick in {1..10}; do
        if grep -Fq '"type":"ack"' "$scratch/service-events"; then
            confirmation=withdrawn
            break
        fi
        kill -0 "$service" 2>/dev/null || break
        sleep 1
    done
    printf '%s\n' "$confirmation" >&9
fi
status=0
wait "$check" || status=$?
check=
cat "$scratch/check-events"
exit "$status"
CHECK
