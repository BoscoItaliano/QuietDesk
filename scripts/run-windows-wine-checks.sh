#!/bin/bash
# Runs the cross-built Windows platform code under Wine in a container: screen capture, the Media Foundation
# encoder and decoder, and a host and a viewer of the Windows build connected to each other. Wine stands in
# for Windows here; its capture path is GDI and its codecs are GStreamer's, not the ones Windows ships.
set -euo pipefail
cd "$(dirname "$0")/.."
./scripts/build-windows.sh --build-only
source scripts/windows-toolchain.sh
# Cargo identifies the current test executable even when older builds share the same cache.
native_test="$(cd windows && cargo test --locked --target x86_64-pc-windows-gnullvm --release -p quietdesk-app --lib --no-run --message-format=json | python3 -c '
import json, sys
builds = (json.loads(line) for line in sys.stdin)
binary, = [row["executable"] for row in builds
           if row.get("executable") and "lib" in row["target"]["kind"] and row["profile"]["test"]]
print(binary)
')"
image=quietdesk-wine-check:local
wine_stage=wine
if [[ "$(docker version --format '{{.Server.Arch}}')" == arm64 ]]; then
    wine_stage=qemu
    image=quietdesk-wine-qemu-check:local
fi
docker build --platform linux/amd64 --target "$wine_stage" -t "$image" -f windows/wine-check.Dockerfile windows >/dev/null
account_server="$CARGO_TARGET_DIR/quietdesk-account-server-wine"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C server build -mod=readonly -o "$account_server" ./cmd/quietdesk-server
id_fixture="$CARGO_TARGET_DIR/quietdesk-id-fixture-wine"
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C server test -mod=readonly -c -o "$id_fixture" ./e2e
export QUIETDESK_WINCHECK_PAIRING_CODE="$(python3 -c 'import os; print(os.urandom(32).hex())')"
# Limit only this container when testing Wine under a CPU translator.
container_args=(--rm --init --network none --platform linux/amd64)
if [[ -n "${QUIETDESK_WINE_CPUSET:-}" ]]; then container_args+=(--cpuset-cpus "$QUIETDESK_WINE_CPUSET"); fi
# The native checks own their Wine prefix, clipboard, desktop and audio server. The media run gets a fresh prefix.
docker run -i "${container_args[@]}" -v "$native_test:/qa/native-tests.exe:ro" "$image" bash -s <<'NATIVE_CHECKS'
set -eu
export LC_ALL=C.UTF-8 XDG_RUNTIME_DIR=/tmp/quietdesk-runtime DISPLAY=:99 WINEDEBUG=-all
test ! -e /dev/snd
install -d -m 700 "$XDG_RUNTIME_DIR"
pulseaudio --daemonize --exit-idle-time=-1
pactl load-module module-null-sink sink_name=quietdesk_test_sink rate=44100 channels=2 >/dev/null
pactl set-default-sink quietdesk_test_sink
Xvfb :99 -screen 0 1280x800x24 -nolisten tcp >/dev/null 2>&1 &
sleep 2
timeout 120 wineboot -i >/dev/null 2>&1
if [[ -x /usr/local/bin/quietdesk-qemu64 ]]; then
    # Go's child process needs the native QEMU loader as well as its Rust parent on ARM/Rosetta.
    helper_tests=(win::tailnet::tests:: win::account::tests::)
    timeout 90 wine /qa/native-tests.exe --skip "${helper_tests[0]}" --skip "${helper_tests[1]}" --test-threads=1
    (
        loader=/usr/lib/wine/wine64
        mv "$loader" "$loader.elf"
        trap 'mv "$loader.elf" "$loader"' EXIT
        printf '%s\n' '#!/bin/sh' 'exec /usr/local/bin/quietdesk-qemu64 -0 /usr/lib/wine/wine64 /usr/lib/wine/wine64.elf "$@"' > "$loader"
        chmod +x "$loader"
        for helper_test in "${helper_tests[@]}"; do
            WINELOADER="$loader" WINELOADERNOEXEC=1 timeout 90 "$loader" /qa/native-tests.exe "$helper_test" --test-threads=1
        done
    )
else
    timeout 90 wine /qa/native-tests.exe --test-threads=1
fi
QUIETDESK_ISOLATED_CLIPBOARD_CHECK=1 timeout 60 wine /qa/native-tests.exe clipboard_native_ --ignored --test-threads=1
audio_test=win::audio::tests::wasapi_virtual_stereo_roundtrip_pause_resume
QUIETDESK_ISOLATED_AUDIO_CHECK=1 timeout 60 wine /qa/native-tests.exe "$audio_test" --exact --ignored --test-threads=1 > /tmp/quietdesk-audio-check.log || {
    cat /tmp/quietdesk-audio-check.log
    exit 1
}
cat /tmp/quietdesk-audio-check.log
grep -qF "test result: ok. 1 passed; 0 failed;" /tmp/quietdesk-audio-check.log
NATIVE_CHECKS

docker run -i "${container_args[@]}" -e QUIETDESK_WINCHECK_PAIRING_CODE -v "$CARGO_TARGET_DIR/x86_64-pc-windows-gnullvm/release:/app:ro" -v "$account_server:/qa/account-server:ro" -v "$id_fixture:/qa/id-fixture:ro" "$image" bash -s <<'WINE_CHECKS'
{
set -o pipefail
export LC_ALL=C.UTF-8 XDG_RUNTIME_DIR=/tmp DISPLAY=:99 WINEDEBUG=-all
Xvfb :99 -screen 0 1280x800x24 -nolisten tcp >/dev/null 2>&1 &
sleep 2
timeout 120 wineboot -i >/dev/null 2>&1
check=/app/quietdesk-wincheck.exe
session_wine=(wine)
if [[ -x /usr/local/bin/quietdesk-qemu64 ]]; then
    # Keep Wine's second loader invocation from switching the session back to Rosetta.
    session_wine=(env WINELOADERNOEXEC=1 /usr/local/bin/quietdesk-qemu64 /usr/lib/wine/wine64)
fi
failed=0
account_data="$(mktemp -d)"
account_server_pid=
id_fixture_pid=
cleanup_account_fixtures() {
    for fixture_pid in "$account_server_pid" "$id_fixture_pid"; do
        if [[ -n "$fixture_pid" ]]; then
            kill "$fixture_pid" 2>/dev/null || :
            wait "$fixture_pid" 2>/dev/null || :
        fi
    done
    rm -rf "$account_data"
}
trap cleanup_account_fixtures EXIT
(umask 077; od -An -tx1 -N32 /dev/urandom | tr -d ' \n' > "$account_data/master")
account_password="$(od -An -tx1 -N24 /dev/urandom | tr -d ' \n')"
account_args=(--data-dir "$account_data/database" --master-key-file "$account_data/master")
/qa/account-server init "${account_args[@]}" >/dev/null || exit 1
printf '%s\n' "$account_password" | /qa/account-server admin create "${account_args[@]}" --username fixture-account --password-stdin >/dev/null || exit 1
account_origin=http://127.0.0.1:45991
/qa/account-server serve "${account_args[@]}" --behind-proxy --listen 127.0.0.1:45991 --public-url "$account_origin" >"$account_data/server.log" 2>&1 &
account_server_pid=$!
account_ready=false
for tick in {1..30}; do
    if (exec 3<>/dev/tcp/127.0.0.1/45991; printf 'GET /healthz HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n' >&3; read -r response <&3; [[ "$response" == HTTP/*\ 200* ]]) 2>/dev/null; then
        account_ready=true
        break
    fi
    sleep 1
done
[[ "$account_ready" == true ]] || exit 1
new_fixture_password() { od -An -tx1 -N24 /dev/urandom | tr -d ' \n'; }
id_host_password="$(new_fixture_password)"
id_viewer_password="$(new_fixture_password)"
id_lockout_password="$(new_fixture_password)"
mkfifo "$account_data/id-stdin"
exec 8<>"$account_data/id-stdin"
QUIETDESK_IDCONNECT_FIXTURE=1 /qa/id-fixture -test.run='^TestNativeIDConnectFixture$' -test.timeout=0 \
    <"$account_data/id-stdin" 8>&- >"$account_data/id-ready" 2>"$account_data/id-service.log" &
id_fixture_pid=$!
printf '{"hostPassword":"%s","viewerPassword":"%s","lockoutPassword":"%s"}\n' "$id_host_password" "$id_viewer_password" "$id_lockout_password" >&8
id_manifest=
for tick in {1..30}; do
    IFS= read -r id_manifest <"$account_data/id-ready" && break
    kill -0 "$id_fixture_pid" 2>/dev/null || break
    sleep 1
done
if [[ "$id_manifest" != *'"type":"ready"'* ]]; then
    echo 'FAIL isolated ID service did not verify its relay' >&2
    exit 1
fi
account_checks() {
    "$@" "$check" account &&
        printf '%s\n' "$account_password" | "$@" "$check" account-host --origin "$account_origin" &&
        printf '%s\n' "$id_manifest" "$id_host_password" "$id_viewer_password" | "$@" "$check" idconnect
}
if [[ -x /usr/local/bin/quietdesk-qemu64 ]]; then
    (
        loader=/usr/lib/wine/wine64
        mv "$loader" "$loader.elf"
        trap 'mv "$loader.elf" "$loader"' EXIT
        printf '%s\n' '#!/bin/sh' 'exec /usr/local/bin/quietdesk-qemu64 -0 /usr/lib/wine/wine64 /usr/lib/wine/wine64.elf "$@"' > "$loader"
        chmod +x "$loader"
        export WINELOADER="$loader" WINELOADERNOEXEC=1
        account_checks timeout 130 "$loader"
    ) || failed=1
else
    account_checks timeout 130 wine || failed=1
fi
# Wine needs a moving picture to fill its codec buffers during the media checks.
(timeout 150 wine clock >/dev/null 2>&1 &)
sleep 6
timeout 60 wine $check capture 2>/dev/null | grep -E "^(PASS|FAIL)" || failed=1
timeout 45 wine $check displays 2>/dev/null | grep -E "^(PASS|FAIL)" || failed=1
timeout 30 wine $check cursor 2>/dev/null | grep -E "^(PASS|FAIL)" || failed=1
timeout 90 wine $check codec --frames 240 2>/dev/null | grep -E "^(codec|PASS|FAIL)" || failed=1
# Start with a closed port so the packaged viewer must reconnect before it can receive video and a cursor.
timeout 90 "${session_wine[@]}" $check viewer --port 45990 --seconds 40 --require-media --require-cursor --require-reconnect --require-display >/tmp/viewer.log 2>&1 &
viewer_pid=$!
for tick in {1..20}; do
    grep -q "^viewer waiting for retry" /tmp/viewer.log && break
    kill -0 "$viewer_pid" 2>/dev/null || break
    sleep 1
done
(timeout 100 "${session_wine[@]}" $check host --port 45990 --seconds 70 >/tmp/host.log 2>&1 &)
if ! wait "$viewer_pid"; then
    grep -E "^((INFO|WARN|ERROR) \[quietdesk_(core::media|windows::win::(pipeline|codec|app))\]|host Ended|rosetta error:)" /tmp/host.log /tmp/viewer.log | tail -35 >&2
    failed=1
fi
grep -E "^(viewer ended|PASS|FAIL)" /tmp/viewer.log
if grep -q 'viewer committed udp media stream' /tmp/viewer.log && grep -q 'viewer decoded continuous udp video' /tmp/viewer.log; then
    echo 'PASS viewer committed and decoded a continuing H.264 stream over verified DTLS datagrams'
else
    grep -E 'media (DTLS|UDP)|committed .* media stream|decoded continuous' /tmp/viewer.log | tail -12
    echo 'FAIL viewer did not confirm continuing UDP video after the opening keyframe'
    failed=1
fi
awk '
function measured(value, calls) {
    return calls > 0 ? value ~ /^[0-9]+([.][0-9]+)?$/ : value == "na"
}
BEGIN {
    split("window_ms capture_calls changed convert_calls encode_calls repeats output queued dropped", counters)
}
/host video stats / {
    sub(/^.*host video stats /, "")
    sub(/\r$/, "")
    delete metric
    for (i = 1; i <= NF; i++) {
        split($i, pair, "=")
        metric[pair[1]] = pair[2]
    }
    windows++
    for (i in counters) if (metric[counters[i]] !~ /^[0-9]+$/) invalid = 1
    capture = metric["capture_calls"] + 0
    convert = metric["convert_calls"] + 0
    encode = metric["encode_calls"] + 0
    if (metric["window_ms"] + 0 < 1000 || metric["source"] !~ /^(gdi|dxgi|mixed)$/ ||
        metric["changed"] + 0 > capture || convert + metric["repeats"] != encode ||
        metric["queued"] + metric["dropped"] != metric["output"] + 0) invalid = 1
    if (!measured(metric["capture_avg_ms"], capture) || !measured(metric["capture_work_avg_ms"], capture) ||
        !measured(metric["capture_wait_avg_ms"], capture) || !measured(metric["convert_avg_ms"], convert) ||
        !measured(metric["encode_avg_ms"], encode) ||
        (metric["process_cpu_ms_per_s"] != "na" && !measured(metric["process_cpu_ms_per_s"], 1))) invalid = 1
    if (metric["capture_avg_ms"] + 0 > 0 && metric["convert_avg_ms"] + 0 > 0 && metric["encode_avg_ms"] + 0 > 0 && !sample) {
        sample = sprintf("window_ms=%d source=%s capture_avg_ms=%s convert_avg_ms=%s encode_avg_ms=%s process_cpu_ms_per_s=%s",
                         metric["window_ms"], metric["source"], metric["capture_avg_ms"], metric["convert_avg_ms"], metric["encode_avg_ms"], metric["process_cpu_ms_per_s"])
    }
    if (!idle && (metric["repeats"] + 0 > 0 || encode == 0))
        idle = sprintf("window_ms=%d changed=%d repeats=%d queued=%d", metric["window_ms"], metric["changed"], metric["repeats"], metric["queued"])
    for (i in counters) total[counters[i]] += metric[counters[i]]
}
END {
    if (invalid || windows < 2 || !sample || !total["changed"] || !total["queued"]) {
        printf "FAIL host video stats windows=%d inconsistent=%d changed=%d queued=%d\n", windows, invalid, total["changed"], total["queued"]
        exit 1
    }
    printf "PASS host video stats windows=%d capture_calls=%d convert_calls=%d encode_calls=%d queued=%d dropped=%d %s\n",
           windows, total["capture_calls"], total["convert_calls"], total["encode_calls"], total["queued"], total["dropped"], sample
    if (idle) print "host idle or repeat window " idle
}' /tmp/host.log || failed=1
exit $failed
} </dev/null
WINE_CHECKS
