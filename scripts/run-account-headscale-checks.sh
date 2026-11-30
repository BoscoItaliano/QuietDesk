#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

if [[ "$#" -eq 2 && "$1" == "--connectivity" && "$2" == "--grants" ]]; then
    "$0" --connectivity
    exec "$0" --grants
fi

prepare=0
case "${1:-}" in
    "") connectivity=0 ;;
    --connectivity) connectivity=1 ;;
    --grants) connectivity=2 ;;
    --prepare) connectivity=0; prepare=1 ;;
    *) echo "Usage: $0 [--connectivity [--grants]|--grants|--prepare]" >&2; exit 2 ;;
esac
[[ "$#" -le 1 ]] || { echo "Usage: $0 [--connectivity [--grants]|--grants|--prepare]" >&2; exit 2; }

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

python3 - "$binary" "$work_root" "$PWD" "$connectivity" <<'PY'
import json
import os
import pathlib
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request

binary, scratch, root = (pathlib.Path(arg).resolve() for arg in sys.argv[1:4])
connectivity = sys.argv[4] != "0"
grants = sys.argv[4] == "2"
server = root / "server"
tailnet = root / "tailnet"


def build_helpers(state):
    helper = state / "QuietDeskTailnet"
    rss_helper = state / "QuietDeskTailnet-rss-fixture"
    derp = state / "private-derp.test"
    tool = ["go", "-C", str(tailnet)]
    flags = ["-mod=readonly", "-tags", "ts_omit_logtail"]
    subprocess.run(tool + ["test", "-c", *flags, "-o", str(derp), "./internal/accountnode"], check=True)
    subprocess.run(tool + ["build", *flags, "-o", str(helper), "."], check=True)
    if grants:
        return helper, None, derp

    # Phase one publishes only the platform line. Build a separately labeled
    # fixture for measuring a second live node without enabling it in the app.
    source = root / "account/kernel/lines.go"
    original = source.read_text()
    before = 'if line.Kind != "platform" {\n\t\t\tcontinue\n\t\t}\n\t\tif line.ID != "platform" ||'
    after = ('synthetic := k.loopback && line.Kind == "headscale" && line.ID == "ln_wp09rss00001"\n'
             '\t\tif line.Kind != "platform" && !synthetic {\n\t\t\tcontinue\n\t\t}\n'
             '\t\tif (!synthetic && line.ID != "platform") ||')
    if original.count(before) != 1:
        sys.exit("Could not apply the isolated two-line RSS fixture")
    override = state / "lines-rss-fixture.go"
    override.write_text(original.replace(before, after, 1))
    overlay = state / "rss-overlay.json"
    overlay.write_text(json.dumps({"Replace": {str(source): str(override)}}))
    subprocess.run(tool + ["build", *flags, "-overlay", str(overlay), "-o", str(rss_helper), "."], check=True)
    return helper, rss_helper, derp


with tempfile.TemporaryDirectory(dir=scratch, prefix="fixture.") as folder:
    state = pathlib.Path(folder)
    derp_fixture = None
    helper = rss_helper = None
    if connectivity:
        helper, rss_helper, derp_program = build_helpers(state)
        ready = state / "derp-map.url"
        derp_fixture = subprocess.Popen(
            [str(derp_program), "-test.run", "^TestHeadscaleConnectivityDERPFixture$"],
            stdin=subprocess.PIPE, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
            env=dict(os.environ, QUIETDESK_ACCOUNT_DERP_READY=str(ready)))
        deadline = time.monotonic() + 10
        while not ready.exists() and time.monotonic() < deadline and derp_fixture.poll() is None:
            time.sleep(.05)
        if not ready.exists():
            derp_fixture.terminate()
            derp_fixture.wait()
            sys.exit("Private DERP fixture did not become ready")
        derp_urls, derp_paths = [ready.read_text().strip()], []
    else:
        derp_urls, derp_paths = [], [str(state / "derp.yaml")]
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        port = listener.getsockname()[1]
    origin = f"http://127.0.0.1:{port}"
    (state / "derp.yaml").write_text("""regions:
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
    config = state / "headscale.yaml"
    config.write_text(f"""
server_url: {origin}
listen_addr: 127.0.0.1:{port}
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
        headscale = subprocess.Popen(command + ["serve"], cwd=state, stdout=log, stderr=log)
        try:
            opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
            start = time.monotonic()
            while headscale.poll() is None and time.monotonic() < start + 15:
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
            key = minted if isinstance(minted, str) else minted["api_key"]
            env = dict(os.environ, QUIETDESK_HEADSCALE_URL=origin, QUIETDESK_HEADSCALE_KEY=key)
            if grants:
                env.update(QUIETDESK_GRANT_NODE_FIXTURE=str(derp_program), QUIETDESK_ACCOUNT_HELPER=str(helper),
                           TS_DEBUG_ALWAYS_USE_DERP="true", TS_DISABLE_PORTMAPPER="true")
                package, test = "./e2e", "^TestRealHeadscaleSessionGrants$"
            elif connectivity:
                env.update(QUIETDESK_ACCOUNT_HELPER=str(helper), QUIETDESK_ACCOUNT_RSS_HELPER=str(rss_helper),
                           TS_DEBUG_ALWAYS_USE_DERP="true", TS_DISABLE_PORTMAPPER="true")
                package, test = "./e2e", "^TestRealHeadscaleAccountConnectivity$"
                if env.get("QUIETDESK_MACOS_ACCOUNT_VIEWER_CHECK"):
                    test = "^TestRealMacAccountViewer$"
            else:
                package, test = "./internal/lines", "^TestHeadscaleIntegration$"
            subprocess.run(["go", "-C", str(server), "test", "-tags", "headscale", package,
                            "-run", test, "-count=1", "-v"], env=env, check=True)
        finally:
            headscale.terminate()
            try:
                headscale.wait(timeout=5)
            except subprocess.TimeoutExpired:
                headscale.kill()
                headscale.wait()
            if derp_fixture is not None:
                derp_fixture.stdin.close()
                try:
                    derp_fixture.wait(timeout=5)
                except subprocess.TimeoutExpired:
                    derp_fixture.kill()
                    derp_fixture.wait()
PY
