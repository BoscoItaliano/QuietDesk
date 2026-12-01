#!/bin/bash
set -euo pipefail
umask 077

usage() {
    echo "Usage: $0 [--pull | --no-build] /path/to/fullchain.pem /path/to/privkey.pem" >&2
    exit 1
}

pull=false
no_build=false
while [[ $# -gt 0 ]]; do
    case "$1" in
        --pull)
            pull=true
            shift
            ;;
        --no-build)
            no_build=true
            shift
            ;;
        --)
            shift
            break
            ;;
        -*)
            usage
            ;;
        *)
            break
            ;;
    esac
done

if [[ "$pull" == true && "$no_build" == true ]] || [[ $# -ne 2 ]]; then
    usage
fi
for source in "$1" "$2"; do
    if [[ ! -f "$source" || ! -r "$source" ]]; then
        echo "The account TLS certificate and key must be readable files." >&2
        exit 1
    fi
done

deployment="$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)"
if [[ -f "$deployment/.env" ]]; then
    while IFS= read -r line || [[ -n "$line" ]]; do
        line="${line%$'\r'}"
        [[ -z "$line" || "$line" == \#* || "$line" != *=* ]] && continue
        key="${line%%=*}"
        value="${line#*=}"
        if [[ "$key" =~ ^(QUIETDESK_|COMPOSE_)[A-Z0-9_]+$ && -z "${!key:-}" ]]; then
            export "$key=$value"
        fi
    done < "$deployment/.env"
fi

for origin in "${QUIETDESK_SERVER_PUBLIC_URL:-}" "${QUIETDESK_HEADSCALE_PUBLIC_URL:-}"; do
    if [[ "$origin" != https://* || "$origin" == *$'\n'* ]]; then
        echo "Set QUIETDESK_SERVER_PUBLIC_URL and QUIETDESK_HEADSCALE_PUBLIC_URL to their HTTPS origins." >&2
        exit 1
    fi
done

if [[ ! -f "$deployment/compose.yaml" || ! -f "$deployment/Dockerfile" ]]; then
    if [[ "$no_build" != true ]]; then
        pull=true
    fi
fi

if [[ -z "${COMPOSE_FILE:-}" ]]; then
    if [[ "$pull" == true || "$no_build" == true ]]; then
        export COMPOSE_FILE="$deployment/compose.image.yaml"
    else
        export COMPOSE_FILE="$deployment/compose.yaml"
    fi
fi

if [[ -n "${QUIETDESK_DEPLOY_WORK_DIR:-}" ]]; then
    scratch="$QUIETDESK_DEPLOY_WORK_DIR"
elif [[ -f "$deployment/../../version.json" ]]; then
    scratch="$deployment/../../work"
else
    scratch="$deployment/.work"
fi
mkdir -p "$scratch"
stage="$(mktemp -d "$scratch/quietdesk-deploy.XXXXXX")"
trap 'rm -rf "$stage"' EXIT
trap 'exit 1' HUP INT TERM
cp -L "$1" "$stage/fullchain.pem"
cp -L "$2" "$stage/privkey.pem"
chmod 600 "$stage/fullchain.pem" "$stage/privkey.pem"

cd "$deployment"
docker compose version >/dev/null
docker info >/dev/null
if [[ "$pull" == true ]]; then
    docker compose pull quietdesk-server
elif [[ "$no_build" != true ]]; then
    docker compose build quietdesk-server
fi
COPYFILE_DISABLE=1 tar -cf "$stage/tls.tar" -C "$stage" fullchain.pem privkey.pem
docker compose run --rm --no-deps --pull never -T --entrypoint /usr/local/bin/provision-server quietdesk-server < "$stage/tls.tar"
docker compose up -d --wait --wait-timeout 90 headscale
network=(
    --control-url "$QUIETDESK_HEADSCALE_PUBLIC_URL"
    --management-url http://headscale:8080
)
state="$(docker compose run --rm --no-deps --pull never -T quietdesk-server networks status "${network[@]}" < /dev/null)"
case "$state" in
    absent)
        # Only the process pipe carries the key. Keep it out of shell variables and container configuration.
        expiry="$(( $(date +%s) + 90 * 86400 ))"
        docker compose exec -T headscale /ko-app/headscale apikeys create --expiration 90d \
            | docker compose run --rm --no-deps --pull never -T quietdesk-server networks ensure "${network[@]}" --key-expires-at "$expiry"
        ;;
    present)
        docker compose run --rm --no-deps --pull never -T quietdesk-server networks ensure "${network[@]}" < /dev/null
        ;;
    *)
        echo "Cannot determine the configured Headscale instance." >&2
        exit 1
        ;;
esac
docker compose up -d --no-build --pull never --force-recreate --wait --wait-timeout 90 quietdesk-server quietdesk-updater
printf 'QuietDesk is ready. First access: %s/setup\n' "${QUIETDESK_SERVER_PUBLIC_URL%/}"
