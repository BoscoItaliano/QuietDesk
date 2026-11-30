#!/usr/bin/env python3
"""Drive the two native account transport fixtures with real local Go kernels."""

import base64
import json
import os
from pathlib import Path
import secrets
import select
import socket
import socketserver
import subprocess
import sys
import tempfile
import threading
import time
import urllib.request
from contextlib import ExitStack

ROOT = Path(__file__).resolve().parents[1]
MAX_FRAME = 1 << 20


def terminate(child):
    if child.poll() is None:
        child.terminate()
        try:
            child.wait(timeout=5)
        except subprocess.TimeoutExpired:
            child.kill()
            child.wait()


class Kernel:
    def __init__(self, helper, state, server, password, platform, stack, username="interop-account", fingerprint=None):
        self.child = subprocess.Popen([helper, "--account", "--state-dir", state, "--test-loopback"],
                                      stdin=subprocess.PIPE, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        stack.callback(terminate, self.child)
        self.lock = threading.Lock()
        self.sequence = 0
        self.call("account.start", {"storageKey": base64.b64encode(secrets.token_bytes(32)).decode(),
                                    "device": {"name": f"{platform} fixture", "platform": platform, "model": "",
                                               "appVersion": "0.8.0", "osVersion": "", "caps": ["host", "viewer", "qdax1"]},
                                    "defaultServer": server if fingerprint is None else "", "foreground": True})
        if fingerprint is not None:
            self.call("account.server.set", {"url": server, "fingerprint": fingerprint})
        self.call("account.login.password", {"username": username, "password": password})
        deadline = time.monotonic() + 25
        while time.monotonic() < deadline:
            state = self.call("account.state", {})
            if state["phase"] == "loggedIn":
                self.device = state["device"]["uuid"]
                return
            if state["login"]["stage"] == "failed":
                break
            time.sleep(.1)
        raise RuntimeError(f"{platform} fixture did not log in")

    def call(self, operation, params):
        self.sequence += 1
        response = self.request({"id": self.sequence, "op": operation, "params": params})
        if "error" in response:
            raise RuntimeError(f"{operation} failed: {response['error']['code']}")
        return response["result"]

    def request(self, request):
        with self.lock:
            self.child.stdin.write(json.dumps(request, separators=(",", ":")).encode() + b"\n")
            self.child.stdin.flush()
            ready, _, _ = select.select([self.child.stdout], [], [], 20)
            if not ready:
                raise RuntimeError("Go bridge did not answer the native test")
            response = json.loads(self.child.stdout.readline(MAX_FRAME + 2))
            if response.get("id") != request["id"]:
                raise RuntimeError("Go bridge returned a different request ID")
            return response


def run_bridge(kernels, executable, probe, fixture, mode):
    class Bridge(socketserver.StreamRequestHandler):
        def handle(self):
            self.request.settimeout(20)
            line = self.rfile.readline(MAX_FRAME + 2)
            if not line.endswith(b"\n") or len(line) > MAX_FRAME + 1:
                return
            request = json.loads(line)
            result = kernels[request.pop("fixturePeer")].request(request)
            self.wfile.write(json.dumps(result, separators=(",", ":")).encode() + b"\n")

    with socketserver.ThreadingTCPServer(("127.0.0.1", 0), Bridge) as bridge:
        bridge.daemon_threads = True
        worker = threading.Thread(target=bridge.serve_forever, daemon=True)
        worker.start()
        try:
            env = dict(os.environ, QUIETDESK_REAL_ACCOUNT_BRIDGE=str(bridge.server_address[1]),
                       QUIETDESK_REAL_SWIFT_DEVICE=kernels["swift"].device, QUIETDESK_REAL_RUST_DEVICE=kernels["rust"].device)
            subprocess.run([executable, probe, fixture, mode], check=True, env=env)
        finally:
            bridge.shutdown()
            worker.join()


def id_fixture(check_root, executable, probe, fixture, helper):
    binary = check_root / "interop-id-service"
    subprocess.run(["go", "-C", str(ROOT / "server"), "test", "-mod=readonly", "-c", "-o", binary, "./e2e"], check=True)
    with tempfile.TemporaryDirectory(dir=fixture, prefix="id-kernels-") as scratch, ExitStack() as stack:
        state = Path(scratch)
        passwords = {role: secrets.token_urlsafe(30) for role in ("host", "viewer", "lockout")}
        process = subprocess.Popen([binary, "-test.run=^TestNativeIDConnectFixture$", "-test.timeout=0"],
                                   env=dict(os.environ, QUIETDESK_IDCONNECT_FIXTURE="1"), stdin=subprocess.PIPE,
                                   stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        stack.callback(terminate, process)
        parameters = {role + "Password": password for role, password in passwords.items()}
        process.stdin.write(json.dumps(parameters).encode() + b"\n")
        process.stdin.flush()
        ready, _, _ = select.select([process.stdout], [], [], 20)
        if not ready:
            raise RuntimeError("ID account fixture did not start")
        description = json.loads(process.stdout.readline(MAX_FRAME + 2))
        if description["type"] != "ready":
            raise RuntimeError("ID account fixture did not verify the relay")
        kernels = {}
        for peer, platform, role in [("rust", "windows", "host"), ("swift", "macos", "viewer"),
                                     ("same", "macos", "host"), ("lockout", "macos", "lockout"),
                                     ("rustlock", "windows", "host"), ("rustviewer", "windows", "viewer")]:
            kernels[peer] = Kernel(helper, state / peer, description["origin"], passwords[role], platform, stack,
                                   description["accounts"][role], description["fingerprint"])
        run_bridge(kernels, executable, probe, fixture, "--id-only")
        process.stdin.close()
        if process.wait(timeout=10) != 0:
            raise RuntimeError("ID account fixture failed during shutdown")


def main():
    check_root, executable, probe, fixture = map(Path, sys.argv[1:5])
    helper = check_root / "interop-account-helper"
    subprocess.run(["go", "-C", str(ROOT / "tailnet"), "build", "-mod=readonly", "-tags", "ts_omit_logtail", "-o", helper, "."],
                   check=True, env=dict(os.environ, CGO_ENABLED="0"))
    if sys.argv[5:] == ["--idconnect-only"]:
        id_fixture(check_root, executable, probe, fixture, helper)
        return
    server = check_root / "interop-account-server"
    subprocess.run(["go", "-C", str(ROOT / "server"), "build", "-mod=readonly", "-o", server, "./cmd/quietdesk-server"], check=True)
    with tempfile.TemporaryDirectory(dir=fixture, prefix="account-kernels-") as scratch, ExitStack() as stack:
        state = Path(scratch)
        master = state / "master"
        fd = os.open(master, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
        with os.fdopen(fd, "w") as handle:
            handle.write(secrets.token_hex(32) + "\n")
        password = secrets.token_urlsafe(30)
        flags = ["--data-dir", state / "server", "--master-key-file", master]
        subprocess.run([server, "init", *flags], check=True, stdout=subprocess.DEVNULL)
        subprocess.run([server, "admin", "create", *flags, "--username", "interop-account", "--password-stdin"],
                       input=password + "\n", text=True, check=True, stdout=subprocess.DEVNULL)
        with socket.socket() as candidate:
            candidate.bind(("127.0.0.1", 0))
            address = f"127.0.0.1:{candidate.getsockname()[1]}"
        origin = f"http://{address}"
        process = subprocess.Popen([server, "serve", *flags, "--behind-proxy", "--listen", address, "--public-url", origin],
                                   stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        stack.callback(terminate, process)
        for _ in range(100):
            try:
                with urllib.request.urlopen(origin + "/healthz", timeout=.5):
                    break
            except OSError:
                if process.poll() is not None:
                    raise RuntimeError("Account fixture server exited")
                time.sleep(.05)
        else:
            raise RuntimeError("Account fixture server did not become healthy")
        kernels = {peer: Kernel(helper, state / peer, origin, password, platform, stack)
                   for peer, platform in [("swift", "macos"), ("rust", "windows")]}

        run_bridge(kernels, executable, probe, fixture, "--account-only")
    id_fixture(check_root, executable, probe, fixture, helper)


if __name__ == "__main__":
    main()
