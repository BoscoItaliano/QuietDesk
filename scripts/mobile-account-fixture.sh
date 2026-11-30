#!/bin/bash
# Shared disposable account service for native mobile interop. Source from the repository root.

stop_mobile_account_fixture() {
    if [[ -n "${mobile_account_fixture_pid:-}" ]]; then
        kill "$mobile_account_fixture_pid" 2>/dev/null || true
        wait "$mobile_account_fixture_pid" 2>/dev/null || true
        mobile_account_fixture_pid=""
    fi
}

start_mobile_account_fixture() {
    mkdir -p "$1"
    fixture_root="$(mktemp -d "$1/quietdesk-account.XXXXXX")"
    fixture_root="$(cd "$fixture_root" && pwd)"
    fixture_binary="${QUIETDESK_MOBILE_ACCOUNT_SERVER_BIN:-$fixture_root/quietdesk-server}"
    if [[ -z "${QUIETDESK_MOBILE_ACCOUNT_SERVER_BIN:-}" ]]; then
        go -C server build -o "$fixture_binary" ./cmd/quietdesk-server
    fi

    openssl ecparam -name prime256v1 -genkey -noout -out "$fixture_root/tls-key.pem" 2>/dev/null
    openssl req -new -x509 -days 2 -key "$fixture_root/tls-key.pem" -out "$fixture_root/tls-cert.pem" \
        -subj '/CN=QuietDesk synthetic mobile account fixture' -addext 'subjectAltName=IP:127.0.0.1' >/dev/null 2>&1
    (umask 077; openssl rand -hex 32 > "$fixture_root/master.key")
    mobile_account_port="$(python3 - <<'PY'
import socket
with socket.socket() as listener:
    listener.bind(("127.0.0.1", 0))
    print(listener.getsockname()[1])
PY
)"
    export QUIETDESK_MOBILE_ACCOUNT_URL="https://127.0.0.1:$mobile_account_port"
    export QUIETDESK_MOBILE_ACCOUNT_FINGERPRINT="$(openssl x509 -in "$fixture_root/tls-cert.pem" -outform der | shasum -a 256 | awk '{print $1}')"
    export QUIETDESK_MOBILE_ACCOUNT_USERNAME="mobile-fixture"
    export QUIETDESK_MOBILE_ACCOUNT_PASSWORD="quietdesk synthetic mobile fixture"
    "$fixture_binary" init --data-dir "$fixture_root/data" --master-key-file "$fixture_root/master.key" >/dev/null
    printf '%s\n' "$QUIETDESK_MOBILE_ACCOUNT_PASSWORD" | "$fixture_binary" admin create \
        --data-dir "$fixture_root/data" --master-key-file "$fixture_root/master.key" \
        --username "$QUIETDESK_MOBILE_ACCOUNT_USERNAME" --password-stdin >/dev/null
    "$fixture_binary" serve --data-dir "$fixture_root/data" --master-key-file "$fixture_root/master.key" \
        --listen "127.0.0.1:$mobile_account_port" --public-url "$QUIETDESK_MOBILE_ACCOUNT_URL" \
        --tls-cert "$fixture_root/tls-cert.pem" --tls-key "$fixture_root/tls-key.pem" \
        --public-cert-sha256 "$QUIETDESK_MOBILE_ACCOUNT_FINGERPRINT" > "$fixture_root/service.log" 2>&1 &
    mobile_account_fixture_pid=$!
    for ((attempt=0; attempt<100; attempt++)); do
        if curl --silent --fail --max-time 1 --cacert "$fixture_root/tls-cert.pem" "$QUIETDESK_MOBILE_ACCOUNT_URL/healthz" >/dev/null; then
            return 0
        fi
        if ! kill -0 "$mobile_account_fixture_pid" 2>/dev/null; then break; fi
        sleep 0.1
    done
    echo "The disposable mobile account fixture did not become ready" >&2
    stop_mobile_account_fixture
    return 1
}
