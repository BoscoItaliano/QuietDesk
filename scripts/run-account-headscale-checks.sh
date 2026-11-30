#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

usage() {
    echo "Usage: $0 [--connectivity] [--grants] [--personal] [--migrate] [--capacity] or $0 --prepare" >&2
    exit 2
}

if [[ "$#" -gt 1 ]]; then
    seen=" "
    for option in "$@"; do
        case "$option" in
            --connectivity|--grants|--personal|--migrate|--capacity) ;;
            *) usage ;;
        esac
        [[ "$seen" != *" $option "* ]] || usage
        seen+="$option "
    done
    for option in "$@"; do
        "$0" "$option"
    done
    exit 0
fi

prepare=0
case "${1:-}" in
    "") mode=upstream ;;
    --connectivity) mode=connectivity ;;
    --grants) mode=grants ;;
    --personal) mode=personal ;;
    --migrate) mode=migrate ;;
    --capacity) mode=capacity ;;
    --prepare) mode=upstream; prepare=1 ;;
    *) usage ;;
esac

version=0.29.8
work_root="$PWD/work/account-headscale"
mkdir -p "$work_root"
if [[ -n "${QUIETDESK_HEADSCALE_BIN:-}" ]]; then
    binary="$QUIETDESK_HEADSCALE_BIN"
else
    case "$(uname -s)" in
        Darwin) system=darwin ;;
        Linux) system=linux ;;
        *) echo "Headscale fixture supports macOS and Linux" >&2; exit 1 ;;
    esac
    case "$(uname -m)" in
        arm64|aarch64) arch=arm64 ;;
        x86_64) arch=amd64 ;;
        *) echo "Headscale fixture requires arm64 or x86_64" >&2; exit 1 ;;
    esac
    asset="headscale_${version}_${system}_${arch}"
    release="https://github.com/juanfont/headscale/releases/download/v${version}"
    binary="$work_root/$asset"
    checksums="$work_root/checksums-$version.txt"
    if [[ ! -f "$checksums" ]]; then
        curl --fail --silent --show-error --location --max-time 180 "$release/checksums.txt" --output "${checksums}.download" || exit 75
        mv "${checksums}.download" "$checksums"
    fi
    if [[ ! -f "$binary" ]]; then
        curl --fail --silent --show-error --location --max-time 180 "$release/$asset" --output "${binary}.download" || exit 75
        mv "${binary}.download" "$binary"
    fi
    python3 - "$binary" "$checksums" "$asset" <<'PY'
import hashlib
import pathlib
import sys

binary, checksum_file = map(pathlib.Path, sys.argv[1:3])
asset = sys.argv[3]
matches = [line.split()[0] for line in checksum_file.read_text().splitlines()
           if len(line.split()) == 2 and line.split()[1].lstrip("*") == asset]
checksum = hashlib.sha256()
with binary.open("rb") as stream:
    for block in iter(lambda: stream.read(1024 * 1024), b""):
        checksum.update(block)
if len(matches) != 1 or checksum.hexdigest() != matches[0]:
    sys.exit(f"Headscale SHA-256 check failed for {asset}")
PY
    chmod +x "$binary"
fi
if [[ ! -x "$binary" ]] || [[ "$("$binary" version --output json | python3 -c 'import json, sys; print(json.load(sys.stdin)["version"])')" != "v$version" ]]; then
    echo "Expected executable Headscale v$version" >&2
    exit 1
fi
if [[ "$prepare" == 1 ]]; then
    python3 -c 'from pathlib import Path; import sys; print(Path(sys.argv[1]).resolve())' "$binary"
    exit 0
fi

python3 - "$binary" "$work_root" "$PWD" "$mode" <<'PY'
import contextlib
import json
import os
import pathlib
import socket
import ssl
import subprocess
import sys
import tempfile
import time
import urllib.request

binary, scratch, root = (pathlib.Path(arg).resolve() for arg in sys.argv[1:4])
mode = sys.argv[4]
apple_viewer = mode == "connectivity" and bool(os.getenv("QUIETDESK_MACOS_ACCOUNT_VIEWER_CHECK"))
server = root / "server"
tailnet = root / "tailnet"


def build_helpers(state):
    helper = state / "QuietDeskTailnet"
    derp = state / "private-derp.test"
    tool = ["go", "-C", str(tailnet)]
    flags = ["-mod=readonly", "-tags", "ts_omit_logtail"]
    subprocess.run(tool + ["test", "-c", *flags, "-o", str(derp), "./internal/accountnode"], check=True)
    build = tool + ["build", *flags]
    if mode == "personal" or (mode == "connectivity" and not apple_viewer):
        # Darwin's system roots ignore SSL_CERT_FILE. The fixture helper accepts
        # a local CA file without modifying the production source or OS trust.
        trust = state / "headscale-fixture-trust.go"
        trust.write_text("""package main

import (
    "crypto/x509"
    "os"
)

func init() {
    path := os.Getenv("QUIETDESK_ACCOUNT_HEADSCALE_FIXTURE_CA")
    if path == "" {
        return
    }
    pem, err := os.ReadFile(path)
    roots := x509.NewCertPool()
    if err != nil || !roots.AppendCertsFromPEM(pem) {
        panic("could not load the Headscale fixture CA")
    }
    x509.SetFallbackRoots(roots)
}
""")
        overlay = state / "headscale-fixture-trust.json"
        virtual = tailnet / "headscale_fixture_trust.go"
        overlay.write_text(json.dumps({"Replace": {str(virtual): str(trust)}}))
        build += ["-overlay", str(overlay)]
    subprocess.run(build + ["-o", str(helper), "."], check=True)
    return helper, derp


def stop_process(process):
    if process.poll() is None:
        process.terminate()
        try:
            process.wait(timeout=5)
        except subprocess.TimeoutExpired:
            process.kill()
            process.wait()


def fixture_tls(state):
    certificate = state / "control-ca.pem"
    key = state / "control-key.pem"
    config = state / "control-tls.cnf"
    config.write_text("""[req]
prompt = no
distinguished_name = name
x509_extensions = ext
[name]
CN = QuietDesk isolated Headscale fixture
[ext]
basicConstraints = critical,CA:TRUE
keyUsage = critical,keyCertSign,digitalSignature,keyEncipherment
extendedKeyUsage = serverAuth
subjectAltName = IP:127.0.0.1
""")
    subprocess.run(
        ["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
         "-config", str(config), "-keyout", str(key), "-out", str(certificate)],
        check=True, capture_output=True,
    )
    return certificate, key


@contextlib.contextmanager
def headscale_fixture(state, derp_urls, derp_paths, tls=False):
    state.mkdir()
    certificate = None
    tls_settings = ""
    if tls:
        certificate, key = fixture_tls(state)
        tls_settings = (f"tls_cert_path: {json.dumps(str(certificate))}\n"
                        f"tls_key_path: {json.dumps(str(key))}\n")
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    scheme = "https" if tls else "http"
    origin = f"{scheme}://127.0.0.1:{port}"
    config = state / "headscale.yaml"
    config.write_text(f"""
server_url: {origin}
{tls_settings}listen_addr: 127.0.0.1:{port}
metrics_listen_addr: ""
grpc_allow_insecure: false
unix_socket: hs.sock
unix_socket_permission: "0600"
noise:
  private_key_path: {json.dumps(str(state / "noise.key"))}
prefixes:
  v4: 100.64.0.0/10
  v6: fd7a:115c:a1e0::/48
derp:
  server:
    enabled: false
  urls: {json.dumps(derp_urls)}
  paths: {json.dumps(derp_paths)}
  auto_update_enabled: false
disable_check_updates: true
dns:
  magic_dns: false
  override_local_dns: false
database:
  type: sqlite
  sqlite:
    path: {json.dumps(str(state / "headscale.db"))}
policy:
  mode: database
log:
  level: error
""")
    command = [str(binary), "--config", str(config)]
    log_file = state / "headscale.log"
    with log_file.open("wb") as log:
        process = subprocess.Popen(command + ["serve"], cwd=state, stdout=log, stderr=log)
        try:
            handlers = [urllib.request.ProxyHandler({})]
            if certificate is not None:
                handlers.append(urllib.request.HTTPSHandler(context=ssl.create_default_context(cafile=str(certificate))))
            opener = urllib.request.build_opener(*handlers)
            start = time.monotonic()
            while process.poll() is None and time.monotonic() < start + 15:
                try:
                    with opener.open(origin + "/version", timeout=1) as response:
                        if response.status == 200 and (state / "hs.sock").exists():
                            break
                except OSError:
                    pass
                time.sleep(.05)
            else:
                sys.exit(log_file.read_text())
            secret = subprocess.run(command + ["--output", "json", "apikeys", "create", "--expiration", "10m"],
                                    cwd=state, check=True, capture_output=True, text=True)
            minted = json.loads(secret.stdout)
            api_key = minted if isinstance(minted, str) else minted["api_key"]
            yield origin, api_key, certificate, process, config
        finally:
            stop_process(process)


def stop_derp(process):
    process.stdin.close()
    try:
        process.wait(timeout=5)
    except subprocess.TimeoutExpired:
        process.kill()
        process.wait()


with tempfile.TemporaryDirectory(dir=scratch, prefix="fixture.") as folder, contextlib.ExitStack() as fixtures:
    state = pathlib.Path(folder)
    if mode != "upstream":
        helper, derp_program = build_helpers(state)
        ready = state / "derp-map.url"
        derp = subprocess.Popen(
            [str(derp_program), "-test.run", "^TestHeadscaleConnectivityDERPFixture$"],
            stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            env=dict(os.environ, QUIETDESK_ACCOUNT_DERP_READY=str(ready)))
        fixtures.callback(stop_derp, derp)
        deadline = time.monotonic() + 10
        while not ready.exists() and time.monotonic() < deadline and derp.poll() is None:
            time.sleep(.05)
        if not ready.exists():
            stop_process(derp)
            sys.exit("Private DERP fixture did not become ready")
        derp_urls, derp_paths = [ready.read_text().strip()], []
    else:
        derp = state / "derp.yaml"
        derp.write_text("""regions:
  999:
    regionid: 999
    regioncode: fixture
    regionname: QuietDesk local test
    nodes:
      - name: local
        regionid: 999
        hostname: 127.0.0.1
        ipv4: 127.0.0.1
        ipv6: none
        derpport: 1
        stunport: -1
""")
        derp_urls, derp_paths = [], [str(derp)]
    origin, key, _, public, _ = fixtures.enter_context(headscale_fixture(state / "public", derp_urls, derp_paths))
    env = dict(os.environ, QUIETDESK_HEADSCALE_URL=origin, QUIETDESK_HEADSCALE_KEY=key)
    outage_path = state / "stop-public"
    if mode != "upstream":
        env.update(QUIETDESK_ACCOUNT_HELPER=str(helper),
                   TS_DEBUG_ALWAYS_USE_DERP="true", TS_DISABLE_PORTMAPPER="true")
    if mode == "grants":
        env.update(QUIETDESK_GRANT_NODE_FIXTURE=str(derp_program))
        package, test = "./e2e", "^TestRealHeadscaleSessionGrants$"
    elif mode == "capacity":
        env.update(QUIETDESK_HEADSCALE_CAPACITY_REAL="1", QUIETDESK_HEADSCALE_CAPACITY_PID=str(public.pid),
                   QUIETDESK_GRANT_NODE_FIXTURE=str(derp_program))
        env.setdefault("QUIETDESK_HEADSCALE_CAPACITY_OUTPUT", str(root / "outputs" / "account-wp43" / "capacity" / "headscale-real.json"))
        package, test = "./e2e", "^TestRealHeadscalePolicyCapacity$"
    elif mode == "migrate":
        target_url, target_key, _, _, _ = fixtures.enter_context(headscale_fixture(state / "migration-target", derp_urls, derp_paths))
        env.update(QUIETDESK_HEADSCALE_MIGRATION_URL=target_url, QUIETDESK_HEADSCALE_MIGRATION_KEY=target_key)
        package, test = "./e2e", "^TestRealHeadscaleInstanceMigration$"
    elif apple_viewer:
        package, test = "./e2e", "^TestRealMacAccountViewer$"
    elif mode in ("connectivity", "personal"):
        personal_url, personal_key, personal_ca, _, personal_config = fixtures.enter_context(
            headscale_fixture(state / "personal", derp_urls, derp_paths, tls=True))
        env.update(QUIETDESK_HEADSCALE_PERSONAL_URL=personal_url, QUIETDESK_HEADSCALE_PERSONAL_KEY=personal_key,
                   QUIETDESK_ACCOUNT_HEADSCALE_FIXTURE_CA=str(personal_ca))
        if mode == "personal":
            env.update(QUIETDESK_HEADSCALE_FIXTURE_BIN=str(binary),
                       QUIETDESK_HEADSCALE_PERSONAL_CONFIG=str(personal_config),
                       QUIETDESK_HEADSCALE_STOP_PUBLIC=str(outage_path))
            package, test = "./e2e", "^TestRealHeadscalePersonalConnectivity$"
        else:
            package, test = "./e2e", "^TestRealHeadscaleAccountConnectivity$"
    else:
        package, test = "./internal/lines", "^TestHeadscaleIntegration$"
    command = ["go", "-C", str(server), "test", "-tags", "headscale", package,
               "-run", test, "-count=1", "-v"]
    if mode != "personal":
        subprocess.run(command, env=env, check=True)
    else:
        # The test requests an outage without taking ownership of any process.
        test_process = subprocess.Popen(command, env=env)
        stopped_public = False
        try:
            while test_process.poll() is None:
                if not stopped_public and outage_path.exists():
                    stop_process(public)
                    outage_path.with_suffix(".done").touch()
                    stopped_public = True
                time.sleep(.05)
            if test_process.returncode != 0:
                raise subprocess.CalledProcessError(test_process.returncode, command)
        finally:
            stop_process(test_process)
PY
