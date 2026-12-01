#!/usr/bin/env python3
"""Test the account deployment with dedicated volumes and loopback HTTPS."""

import argparse
import http.cookiejar
import json
import os
from pathlib import Path
import secrets
import shutil
import socket
import ssl
import subprocess
import tempfile
from html.parser import HTMLParser
from urllib.error import HTTPError
from urllib.parse import urlencode
from urllib.request import HTTPCookieProcessor, HTTPSHandler, Request, build_opener


ROOT = Path(__file__).resolve().parents[1]
DEPLOY = ROOT / "server" / "deploy"
DATA = "/var/lib/quietdesk-server"
PROXY_IMAGE = "docker.io/library/nginx:1.30.7-alpine@sha256:caf4e1e032a20f9c3c5e28fc7f25ffd768ad8677b4975c54193075997b3a97e3"


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


class FormFields(HTMLParser):
    def __init__(self, html):
        super().__init__()
        self.fields = {}
        self.feed(html)

    def handle_starttag(self, tag, attrs):
        field = dict(attrs)
        if tag == "input" and field.get("type") == "hidden" and field.get("value"):
            self.fields.setdefault(field["name"], field["value"])


def available_ports():
    with socket.socket() as first, socket.socket() as second, socket.socket(type=socket.SOCK_DGRAM) as stun:
        first.bind(("127.0.0.1", 0))
        second.bind(("127.0.0.1", 0))
        stun.bind(("127.0.0.1", 0))
        return [value.getsockname()[1] for value in (first, second, stun)]


def proxy_config():
    return """map $http_upgrade $upstream_connection {
    default upgrade;
    '' close;
}
server {
    listen 8443 ssl;
    server_name localhost;
    ssl_certificate /fixture/fullchain.pem;
    ssl_certificate_key /fixture/privkey.pem;

    location ~ ^/(key|ts2021|derp|derp/probe|derp/latency-check|bootstrap-dns|machine/ping-response)$ {
        proxy_pass http://headscale:8080;
        proxy_http_version 1.1;
        proxy_set_header Host $http_host;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection $upstream_connection;
    }
    location / { return 404; }
}
"""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    group = parser.add_mutually_exclusive_group()
    group.add_argument("--image", help="pull and test a published image with only deployment files, without Go sources")
    group.add_argument("--local-image", help="test a prebuilt local image with only deployment files, without Go sources")
    parser.add_argument("--expected-version", help="expected server version reported by /api/v1/server/info")
    arguments = parser.parse_args()
    expected_version = arguments.expected_version or json.loads((ROOT / "version.json").read_text())["version"]

    subprocess.run(["docker", "info", "--format", "{{.ServerVersion}}"], check=True, stdout=subprocess.DEVNULL)
    (ROOT / "work").mkdir(exist_ok=True)
    with tempfile.TemporaryDirectory(prefix="account-docker-", dir=ROOT / "work") as scratch:
        state = Path(scratch)
        deployment = DEPLOY
        base_compose = DEPLOY / "compose.yaml"
        prebuilt = arguments.image or arguments.local_image
        if prebuilt:
            deployment = state / "deployment"
            (deployment / "headscale").mkdir(parents=True)
            for filename in ("deploy.sh", "compose.image.yaml", "compose.env.example"):
                shutil.copy2(DEPLOY / filename, deployment / filename)
            shutil.copy2(DEPLOY / "headscale" / "config.yaml", deployment / "headscale" / "config.yaml")
            base_compose = deployment / "compose.image.yaml"

        certificate, key = state / "fullchain.pem", state / "privkey.pem"
        subprocess.run(["openssl", "req", "-x509", "-newkey", "rsa:2048", "-nodes", "-days", "1",
                        "-subj", "/CN=localhost", "-addext", "subjectAltName=DNS:localhost,IP:127.0.0.1",
                        "-keyout", str(key), "-out", str(certificate)],
                       check=True, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        key.chmod(0o600)
        account_port, control_port, stun_port = available_ports()
        account = f"https://127.0.0.1:{account_port}"
        control = f"https://127.0.0.1:{control_port}"
        project = "qda-check-" + secrets.token_hex(8)
        (state / "proxy.conf").write_text(proxy_config())
        # Compose also accepts JSON files. Absolute paths keep fixtures outside the build context.
        override = state / "compose.json"
        override.write_text(json.dumps({"services": {"test-proxy": {
            "image": PROXY_IMAGE,
            "healthcheck": {
                "test": ["CMD", "wget", "--no-check-certificate", "-q", "-T", "2", "-O", "/dev/null",
                         "https://127.0.0.1:8443/derp/probe"],
                "interval": "2s", "timeout": "3s", "retries": 10,
            },
            "ports": [f"127.0.0.1:{control_port}:8443/tcp"],
            "volumes": [
                f"{state / 'proxy.conf'}:/etc/nginx/conf.d/default.conf:ro",
                f"{state}:/fixture:ro",
            ],
        }}}))
        env = dict(os.environ, COMPOSE_PROJECT_NAME=project,
                   COMPOSE_FILE=os.pathsep.join((str(base_compose), str(override))),
                   QUIETDESK_ACCOUNT_IMAGE=prebuilt or project + ":test",
                   QUIETDESK_SERVER_BIND="127.0.0.1", QUIETDESK_SERVER_PORT=str(account_port),
                   QUIETDESK_SERVER_PUBLIC_URL=account, QUIETDESK_HEADSCALE_PUBLIC_URL=control,
                   QUIETDESK_HEADSCALE_STUN_BIND="127.0.0.1", QUIETDESK_HEADSCALE_STUN_PORT=str(stun_port),
                   QUIETDESK_DEPLOY_WORK_DIR=scratch)

        def docker(*args, timeout=120, check=True):
            result = subprocess.run(["docker", *args], env=env, text=True, capture_output=True, timeout=timeout)
            if check and result.returncode != 0:
                raise RuntimeError(f"Docker fixture command failed ({result.returncode}): {result.stderr[-4000:]}")
            return result.stdout

        def compose(*args, **opts):
            return docker("compose", *args, **opts)

        def deploy():
            deploy_args = [str(deployment / "deploy.sh")]
            if arguments.image:
                deploy_args.append("--pull")
            elif arguments.local_image:
                deploy_args.append("--no-build")
            deploy_args.extend([str(certificate), str(key)])
            result = subprocess.run(deploy_args, env=env, text=True, capture_output=True, timeout=600)
            if result.returncode != 0:
                raise RuntimeError("Account deploy failed:\n" + result.stdout[-4000:] + result.stderr[-5000:])
            require(f"{account}/setup" in result.stdout, "Deployment omitted the first access URL")

        trust = ssl.create_default_context(cafile=str(certificate))
        web = build_opener(HTTPSHandler(context=trust), HTTPCookieProcessor(http.cookiejar.CookieJar()))

        def request(url, data=None, expected=200):
            headers = {}
            if data is not None:
                data = urlencode(data).encode()
                headers["Origin"] = account
            try:
                response = web.open(Request(url, data=data, headers=headers), timeout=10)
            except HTTPError as exc:
                response = exc
            with response:
                require(response.status == expected, f"{url} returned HTTP {response.status}, expected {expected}")
                return response.read().decode("utf-8")

        def server_id():
            payload = json.loads(request(account + "/api/v1/server/info"))
            require(payload["features"]["platformNetwork"], "Service omitted public network capability")
            require(payload["version"] == expected_version,
                    f"Container reported version {payload['version']!r}, expected {expected_version!r}")
            return payload["serverID"]

        def master_digest():
            return compose("exec", "-T", "quietdesk-server", "sha256sum", DATA + "/master.key").split()[0]

        def api_keys():
            return len(json.loads(compose("exec", "-T", "headscale", "/ko-app/headscale", "apikeys", "list", "-o", "json")))

        try:
            if prebuilt:
                require({path.name for path in deployment.iterdir()} == {"deploy.sh", "compose.image.yaml", "compose.env.example", "headscale"},
                        "Standalone image deployment directory contains unexpected source files")
            services = json.loads(compose("config", "--format", "json"))["services"]
            require(all(port["protocol"] == "udp" for port in services["headscale"].get("ports", [])),
                    "Headscale publishes a TCP management listener")
            require(services["quietdesk-server"]["read_only"] and services["quietdesk-server"]["user"] == "65532:65532",
                    "Account container lost nonroot / read-only defaults")
            server_targets = {mount["target"] for mount in services["quietdesk-server"]["volumes"]}
            require("/var/run/docker.sock" not in server_targets, "Account container must not mount docker.sock")
            updater_svc = services["quietdesk-updater"]
            require(updater_svc["network_mode"] == "none" and updater_svc["read_only"] and updater_svc["user"] == "0:65532"
                    and "no-new-privileges:true" in updater_svc["security_opt"],
                    "Updater sidecar lost network_mode:none / read-only / non-escalating restrictions")
            require("relay" not in services and "relay-provision" not in services, "Relay should be opt-in")
            relay_services = json.loads(compose("--profile", "relay", "--profile", "relay-tools", "config", "--format", "json"))["services"]
            if prebuilt:
                require(all("build" not in service for service in relay_services.values()),
                        "Image deployment configuration still references local build contexts")
            relay, provision = relay_services["relay"], relay_services["relay-provision"]
            require(relay["user"] == "65532:65532" and relay["read_only"] and "no-new-privileges:true" in relay["security_opt"],
                    "Optional relay lost the standalone container restrictions")
            relay_mounts = {mount["target"]: (mount["source"], mount.get("read_only", False)) for mount in relay["volumes"]}
            provision_mounts = {mount["target"]: mount["source"] for mount in provision["volumes"]}
            require(relay_mounts == {"/etc/quietdesk-relay": ("relay-tls", True), "/var/lib/quietdesk-relay": ("relay-state", False)} and
                    provision_mounts == {path: source for path, (source, _) in relay_mounts.items()} and provision["network_mode"] == "none",
                    "Optional relay and provisioner do not share isolated state and TLS volumes")
            deploy()
            compose("up", "-d", "--wait", "--wait-timeout", "40", "test-proxy")
            health = json.loads(request(account + "/healthz"))
            require(health == {"ok": True, "database": True, "keys": True}, "Account health did not cover its database and signing keys")
            require(compose("exec", "-T", "quietdesk-server", "id", "-u").strip() == "65532", "Account service runs as root")
            require(compose("exec", "-T", "quietdesk-server", "stat", "-c", "%a", DATA + "/master.key").strip() == "600",
                    "Master key mode differs from 0600")
            require(len(request(control + "/key?v=130")) > 0, "Public proxy did not reach the Headscale control listener")
            request(control + "/derp/probe")
            request(control + "/api/v1/node", expected=404)
            request(control + "/swagger/v1/openapiv2.json", expected=404)
            print("PASS HTTPS health, nonroot read-only account service, public DERP and internal Headscale management")

            original_id, original_master = server_id(), master_digest()
            require(api_keys() == 1, "Bootstrapping did not create exactly one API key")
            require("创建超级管理员" in request(account + "/setup"), "Network bootstrap consumed the setup wizard")
            deploy()
            require(server_id() == original_id and master_digest() == original_master,
                    "Second deploy replaced the account identity or master key")
            require(api_keys() == 1, "Second deploy minted another Headscale API key")
            print("PASS repeat deployment preserves serverID, master fingerprint, and Headscale API key count")

            setup = FormFields(request(account + "/setup")).fields
            require("csrf" in setup, "Setup did not render a CSRF form")
            request(account + "/setup", {"csrf": setup["csrf"], "origin": account, "username": "fixture-admin",
                                          "displayName": "Deployment fixture", "password": secrets.token_urlsafe(26)})
            request(account + "/setup", expected=404)
            page = request(account + "/admin/networks")
            fields = FormFields(page).fields
            require("csrf" in fields and "id" in fields and control in page and "正常 v0.29.8" in page,
                    "Bootstrap did not add a healthy public network to the admin console")
            checked = request(account + "/admin/networks", {"csrf": fields["csrf"], "id": fields["id"], "action": "check"})
            require("网络操作已完成" in checked and "正常 v0.29.8" in checked, "Admin Headscale self-check did not complete")
            upgrade_page = request(account + "/admin/upgrade")
            require("在线就绪" in upgrade_page and "检查 GitHub 新镜像" in upgrade_page,
                    "Admin upgrade page did not report a live updater sidecar")
            upgrade_status = json.loads(request(account + "/admin/upgrade/status"))
            require(upgrade_status["daemonOnline"] is True and upgrade_status["localVersion"] == expected_version,
                    "Admin upgrade status endpoint did not report live daemon readiness")
            print("PASS setup creates the first superadmin and the console validates Headscale and updater sidecar")
        finally:
            compose("down", "--volumes", "--remove-orphans", timeout=180)
            if not prebuilt:
                docker("image", "rm", env["QUIETDESK_ACCOUNT_IMAGE"], check=False)


if __name__ == "__main__":
    main()
