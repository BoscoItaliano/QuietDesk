#!/bin/sh
set -eu
umask 077

data="${QUIETDESK_SERVER_DATA_DIR:?}"
master="${QUIETDESK_SERVER_MASTER_KEY_FILE:?}"
stage="$(mktemp -d "$data/.provision.XXXXXX")"
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM

tar -xf - -C "$stage" fullchain.pem privkey.pem
openssl x509 -in "$stage/fullchain.pem" -pubkey -noout > "$stage/cert-public"
openssl pkey -in "$stage/privkey.pem" -passin pass: -pubout > "$stage/key-public"
if ! cmp -s "$stage/cert-public" "$stage/key-public"; then
    echo "The TLS certificate and private key do not match." >&2
    exit 1
fi
cat "$stage/fullchain.pem" > "$stage/tls.pem"
printf '\n' >> "$stage/tls.pem"
cat "$stage/privkey.pem" >> "$stage/tls.pem"
chmod 600 "$stage/tls.pem"

if [ ! -e "$master" ]; then
    if [ -e "$data/quietdesk.db" ]; then
        echo "The existing database needs its original master key." >&2
        exit 1
    fi
    openssl rand -hex 32 > "$stage/master.key"
    if ! ln "$stage/master.key" "$master" 2>/dev/null && [ ! -f "$master" ]; then
        echo "Cannot create the master key in the data volume." >&2
        exit 1
    fi
fi

quietdesk-server init >/dev/null
if ! cmp -s "$stage/tls.pem" "$data/tls.pem"; then
    mv -f "$stage/tls.pem" "$data/tls.pem"
fi
