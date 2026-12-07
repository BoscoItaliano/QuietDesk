#!/bin/bash
# Checks that the unattended service admits a paired viewer to an X display with no approval,
# and that it reaches the display through the cookie file it was pointed at.
set -euo pipefail

client="${1:?Usage: $0 /path/to/quietdesk}"
for tool in Xvfb xauth openssl; do
    command -v "$tool" >/dev/null || { echo "Missing $tool" >&2; exit 2; }
done

work="$(mktemp -d)"
pids=()
cleanup() {
    for pid in ${pids[@]+"${pids[@]}"}; do kill "$pid" 2>/dev/null || true; done
    wait 2>/dev/null || true
    rm -rf -- "$work"
}
trap cleanup EXIT

display=":$((200 + RANDOM % 300))"
xauth -f "$work/cookie" add "$display" . "$(openssl rand -hex 16)"
xauth -f "$work/other" add "$display" . "$(openssl rand -hex 16)"
Xvfb "$display" -auth "$work/cookie" -screen 0 1280x720x24 -nolisten tcp >"$work/xvfb.log" 2>&1 &
pids+=($!)
for _ in $(seq 50); do
    [[ -S "/tmp/.X11-unix/X${display#:}" ]] && break
    sleep 0.1
done
[[ -S "/tmp/.X11-unix/X${display#:}" ]] || { cat "$work/xvfb.log" >&2; echo "Xvfb did not start" >&2; exit 1; }

code="$(openssl rand -hex 32)"
serve() { # state directory, port, cookie file
    install -d -m 0700 "$1"
    printf '%s\n' "$code" > "$1/key"
    printf '127.0.0.1:%s\n' "$2" > "$1/bind"
    env -u DISPLAY QUIETDESK_UNATTENDED_DIR="$1" QUIETDESK_UNATTENDED_DISPLAY="$display" XAUTHORITY="$3" \
        "$client" unattended run >"$1/log" 2>&1 &
    pids+=($!)
    for _ in $(seq 50); do
        grep -q '正在监听' "$1/log" && return
        sleep 0.1
    done
    cat "$1/log" >&2
    echo "The unattended service did not start" >&2
    exit 1
}
probe() { printf '%s\n' "$code" | timeout 40 "$client" lan probe 127.0.0.1 "$1"; }

port=$((20000 + RANDOM % 20000))
serve "$work/right" "$port" "$work/cookie"
# Two connections in a row: the code stays valid and nobody approves either of them.
for attempt in 1 2; do
    hello="$(probe "$port")" || { cat "$work/right/log" >&2; echo "Probe $attempt failed" >&2; exit 1; }
    python3 - "$hello" <<'PY'
import json, sys
hello = json.loads(sys.argv[1])
assert hello["name"], hello
assert (hello["width"], hello["height"]) == (1280, 720), hello
PY
done

if printf '%s\n' "$(openssl rand -hex 32)" | timeout 40 "$client" lan probe 127.0.0.1 "$port" >/dev/null 2>&1; then
    echo "A wrong pairing code was accepted" >&2
    exit 1
fi

wrong=$((port + 1))
serve "$work/wrong" "$wrong" "$work/other"
if probe "$wrong" >/dev/null 2>&1; then
    echo "The display opened without its cookie" >&2
    exit 1
fi
echo "Linux unattended checks passed: $hello"
