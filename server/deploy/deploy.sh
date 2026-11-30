#!/bin/bash
set -euo pipefail
umask 077

if [[ $# -ne 2 ]]; then
    echo "Usage: $0 /path/to/fullchain.pem /path/to/privkey.pem" >&2
    exit 1
fi
for source in "$@"; do
    if [[ ! -f "$source" || ! -r "$source" ]]; then
        echo "The account TLS certificate and key must be readable files." >&2
        exit 1
    fi
done
for origin in "${QUIETDESK_SERVER_PUBLIC_URL:-}" "${QUIETDESK_HEADSCALE_PUBLIC_URL:-}"; do
    if [[ "$origin" != https://* || "$origin" == *$'\n'* ]]; then
        echo "Set QUIETDESK_SERVER_PUBLIC_URL and QUIETDESK_HEADSCALE_PUBLIC_URL to their HTTPS origins." >&2
        exit 1
    fi
done
deployment="$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)"
export COMPOSE_FILE="${COMPOSE_FILE:-$deployment/compose.yaml}"
scratch="${QUIETDESK_DEPLOY_WORK_DIR:-$deployment/../../work}"
mkdir -p "$scratch"
stage="$(mktemp -d "$scratch/quietdesk-deploy.XXXXXX")"
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM
cp -L "$1" "$stage/fullchain.pem"
cp -L "$2" "$stage/privkey.pem"
chmod 600 "$stage/fullchain.pem" "$stage/privkey.pem"

docker compose version >/dev/null
docker info >/dev/null
docker compose build quietdesk-server
COPYFILE_DISABLE=1 tar -cf "$stage/tls.tar" -C "$stage" fullchain.pem privkey.pem
docker compose run --rm --no-deps -T --entrypoint /usr/local/bin/provision-server quietdesk-server < "$stage/tls.tar"
docker compose up -d --wait --wait-timeout 90 headscale
network=(
    --control-url "$QUIETDESK_HEADSCALE_PUBLIC_URL"
    --management-url http://headscale:8080
)
state="$(docker compose run --rm --no-deps -T quietdesk-server networks status "${network[@]}" < /dev/null)"
case "$state" in
    absent)
        # Only the process pipe carries the key. Keep it out of shell variables and container configuration.
        expiry="$(( $(date +%s) + 90 * 86400 ))"
        docker compose exec -T headscale /ko-app/headscale apikeys create --expiration 90d \
            | docker compose run --rm --no-deps -T quietdesk-server networks ensure "${network[@]}" --key-expires-at "$expiry"
        ;;
    present)
        docker compose run --rm --no-deps -T quietdesk-server networks ensure "${network[@]}" < /dev/null
        ;;
    *)
        echo "Cannot determine the configured Headscale instance." >&2
        exit 1
        ;;
esac
docker compose up -d --no-build --force-recreate --wait --wait-timeout 90 quietdesk-server
printf 'QuietDesk is ready. First access: %s/setup\n' "${QUIETDESK_SERVER_PUBLIC_URL%/}"
