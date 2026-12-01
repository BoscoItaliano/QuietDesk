#!/bin/sh
set -eu
umask 077

usage() {
    echo "Usage: $0 [--pull] [--account-compose] [--ticket-key-file FILE --ticket-issuer ID --node-id ID [--no-access-key|--with-access-key]] --ip SERVER_IP | FULLCHAIN KEY" >&2
    exit 1
}

pull=false
account=false
ticket_file=''
issuer=''
node=''
access=''
while [ "$#" -gt 0 ]; do
    case "$1" in
        --pull) pull=true; shift ;;
        --account-compose) account=true; shift ;;
        --ticket-key-file)
            [ "$#" -gt 1 ] && [ -n "$2" ] && [ -z "$ticket_file" ] || usage
            ticket_file="$2"; shift 2 ;;
        --ticket-issuer)
            [ "$#" -gt 1 ] && [ -n "$2" ] && [ -z "$issuer" ] || usage
            issuer="$2"; shift 2 ;;
        --node-id)
            [ "$#" -gt 1 ] && [ -n "$2" ] && [ -z "$node" ] || usage
            node="$2"; shift 2 ;;
        --no-access-key|--with-access-key)
            [ -z "$access" ] || usage
            access="$1"; shift ;;
        --ip) break ;;
        --) shift; break ;;
        -*) usage ;;
        *) break ;;
    esac
done
[ "$#" -eq 2 ] || usage
if [ -n "$ticket_file$issuer$node$access" ]; then
    [ -n "$ticket_file" ] && [ -n "$issuer" ] && [ -n "$node" ] || usage
    if ! [ -f "$ticket_file" ] || ! [ -r "$ticket_file" ]; then
        echo 'Ticket public keys must be a readable file.' >&2
        exit 1
    fi
fi

ip=''
if [ "$1" = --ip ]; then
    ip="$2"
    case "$ip" in
        ''|*[!0-9a-fA-F:.]*) echo 'Expected an IPv4 or IPv6 address without brackets or port.' >&2; exit 1 ;;
    esac
else
    for source in "$1" "$2"; do
        if ! [ -f "$source" ] || ! [ -r "$source" ]; then
            echo 'Certificate and private key must be readable files.' >&2
            exit 1
        fi
    done
fi

deployment="$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)"
configuration=compose.yaml
provision=provision
if [ "$account" = true ]; then
    if [ "$pull" = true ] || [ ! -f "$deployment/../server/deploy/compose.yaml" ]; then
        pull=true
        configuration="$deployment/../server/deploy/compose.image.yaml"
    else
        configuration="$deployment/../server/deploy/compose.yaml"
    fi
    provision=relay-provision
else
    if [ ! -f "$deployment/compose.yaml" ]; then pull=true; fi
    if [ "$pull" = true ]; then configuration=compose.image.yaml; fi
fi
case "$configuration" in /*) compose_path="$configuration" ;; *) compose_path="$deployment/$configuration" ;; esac
if [ ! -r "$compose_path" ]; then
    echo "Missing $configuration; use the matching deployment configuration." >&2
    exit 1
fi
mkdir -p "$deployment/../work"
staging="$(mktemp -d "$deployment/../work/relay-deploy.XXXXXX")"
trap 'rm -rf "$staging"' EXIT

archive=''
if [ -z "$ip" ]; then
    # Follow certificate-manager symlinks on the host; no host directory is mounted.
    cp -L "$1" "$staging/fullchain.pem"
    cp -L "$2" "$staging/privkey.pem"
    chmod 600 "$staging/fullchain.pem" "$staging/privkey.pem"
    set -- fullchain.pem privkey.pem
else
    set --
fi
if [ -n "$ticket_file" ]; then
    cp -L "$ticket_file" "$staging/ticket.keys"
    chmod 600 "$staging/ticket.keys"
    set -- "$@" ticket.keys
fi
if [ "$#" -gt 0 ]; then
    archive="$staging/provision.tar"
    COPYFILE_DISABLE=1 tar -cf "$archive" -C "$staging" "$@"
fi

cd "$deployment"
compose() { docker compose -f "$configuration" "$@"; }
docker compose version >/dev/null
docker info >/dev/null
if [ "$pull" = true ]; then
    compose pull relay
else
    compose build relay
fi

set --
if [ -n "$ticket_file" ]; then
    set -- --ticket-issuer "$issuer" --node-id "$node"
    if [ -n "$access" ]; then set -- "$@" "$access"; fi
fi
if [ -n "$ip" ]; then set -- "$@" --ip "$ip"; fi
compose run --rm --no-deps --pull never -T "$provision" "$@" < "${archive:-/dev/null}"
compose up -d --no-build --pull never --force-recreate --wait --wait-timeout 60 relay
if compose exec -T relay test -r /var/lib/quietdesk-relay/access.key; then
    echo 'Relay is healthy. Retrieve the access key privately with:'
    echo "  docker compose -f \"$compose_path\" exec -T relay cat /var/lib/quietdesk-relay/access.key"
else
    echo 'Relay is healthy. This node uses account tickets without an access key.'
fi
