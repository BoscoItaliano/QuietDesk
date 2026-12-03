#!/bin/bash
# Ordinary same-account Windows transport in a disposable Wine container.
set -euo pipefail
cd "$(dirname "$0")/.."
export CARGO_BUILD_JOBS=1 GOFLAGS="${GOFLAGS:+$GOFLAGS }-p=1" QUIETDESK_SKIP_ARM64_OPENSSL=1
source scripts/windows-toolchain.sh
image=quietdesk-wine-check:local
if [[ "$(docker version --format '{{.Server.Arch}}')" == arm64 ]]; then
    image=quietdesk-wine-qemu-check:local
fi
docker image inspect "$image" >/dev/null
(cd windows && cargo build --locked --release --target x86_64-pc-windows-gnullvm -p quietdesk-app --bin quietdesk-wincheck)
mkdir -p "$PWD/work"
scratch="$(mktemp -d "$PWD/work/account-failover.XXXXXXXX")"
trap 'rm -rf "$scratch"' EXIT
cp "$CARGO_TARGET_DIR/x86_64-pc-windows-gnullvm/release/quietdesk-wincheck.exe" "$scratch/check.exe"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C server test -mod=readonly -c -o "$scratch/fixture" ./e2e
docker run -i --rm --init --pull never --network none --cap-add NET_ADMIN --platform linux/amd64 \
    -v "$scratch/check.exe:/qa/check.exe:ro" \
    -v "$scratch/fixture:/qa/fixture:ro" "$image" bash -s <<'CHECK'
set -euo pipefail
export LC_ALL=C.UTF-8 DISPLAY=:99 WINEDEBUG=-all
test ! -e /dev/snd
Xvfb :99 -screen 0 1280x800x24 -nolisten tcp >/dev/null 2>&1 &
sleep 2
timeout 120 wineboot -i >/dev/null 2>&1
wine_command=(wine)
if [[ -x /usr/local/bin/quietdesk-qemu64 ]]; then
    loader=/usr/lib/wine/wine64
    mv "$loader" "$loader.elf"
    printf '%s\n' '#!/bin/sh' 'exec /usr/local/bin/quietdesk-qemu64 -0 /usr/lib/wine/wine64 /usr/lib/wine/wine64.elf "$@"' > "$loader"
    chmod +x "$loader"
    export WINELOADER="$loader" WINELOADERNOEXEC=1
    wine_command=("$loader")
fi
state="$(mktemp -d)"
mkfifo "$state/input"
exec 8<>"$state/input"
password="$(od -An -tx1 -N24 /dev/urandom | tr -d ' \n')"
QUIETDESK_ACCOUNT_FAILOVER_FIXTURE=1 /qa/fixture -test.run='^TestNativeAccountFailoverFixture$' -test.timeout=180s \
    <"$state/input" 8>&- >"$state/service" 2>&1 &
service=$!
printf '%s\n' "$password" >&8
manifest=
for tick in {1..30}; do
    if [[ -s "$state/service" ]]; then IFS= read -r manifest <"$state/service"; break; fi
    kill -0 "$service" 2>/dev/null || break
    sleep 1
done
if [[ "$manifest" != *'"type":"ready"'* ]]; then
    cat "$state/service" >&2
    exit 1
fi
printf '%s\n' "$manifest" "$password" | timeout 105 "${wine_command[@]}" /qa/check.exe account-failover 8>&-
# Closing the only remaining write descriptor lets the service tear down its private database.
exec 8>&-
wait "$service"
CHECK
