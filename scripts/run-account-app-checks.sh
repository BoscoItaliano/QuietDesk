#!/bin/bash
set -euo pipefail

cd "$(dirname "$0")/.."
check_root="${QUIETDESK_CHECK_BUILD_DIR:-$PWD/work/account-app-checks}"
mkdir -p "$check_root"
check_root="$(cd "$check_root" && pwd -P)"
export CLANG_MODULE_CACHE_PATH="$check_root/ModuleCache"
export SWIFTPM_MODULECACHE_OVERRIDE="$CLANG_MODULE_CACHE_PATH"
mkdir -p "$CLANG_MODULE_CACHE_PATH"

CGO_ENABLED=0 go -C tailnet build -mod=readonly -tags ts_omit_logtail -o "$check_root/QuietDeskTailnet" .
go -C server build -mod=readonly -o "$check_root/quietdesk-server" ./cmd/quietdesk-server
swift_build=(swift build --scratch-path "$check_root" --disable-sandbox --cache-path "$check_root/cache" \
    --config-path "$check_root/configuration" --security-path "$check_root/security")
"${swift_build[@]}" --target QuietDeskCore
build_directory="$("${swift_build[@]}" --show-bin-path)"
core_objects=("$build_directory"/QuietDeskCore.build/*.swift.o)
swiftc -parse-as-library -target "$(uname -m)-apple-macosx14.0" \
    -module-cache-path "$build_directory/ModuleCache" -I "$build_directory/Modules" \
    "${core_objects[@]}" Sources/QuietDesk/AppDataLocation.swift Sources/QuietDesk/KeyStore.swift \
    Sources/QuietDesk/AccountKernelProcess.swift Sources/QuietDesk/AccountModel.swift \
    AppChecks/AccountKernelChecks.swift -o "$build_directory/AccountKernelChecks"

python3 - "$check_root" "$build_directory/AccountKernelChecks" <<'PYTHON'
import os
from pathlib import Path
import secrets
import socket
import subprocess
import sys
import tempfile
import time
import urllib.request

root = Path(sys.argv[1])
checks = Path(sys.argv[2])
with tempfile.TemporaryDirectory(prefix="fixture.", dir=root) as temporary:
    work = Path(temporary)
    master = work / "master"
    fd = os.open(master, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    with os.fdopen(fd, "w") as file:
        file.write(secrets.token_hex(32) + "\n")
    password = secrets.token_urlsafe(28)
    server = root / "quietdesk-server"
    flags = ["--data-dir", str(work / "server"), "--master-key-file", str(master)]
    subprocess.run([server, "init", *flags], check=True, stdout=subprocess.DEVNULL)
    subprocess.run([server, "admin", "create", *flags, "--username", "fixture-account", "--password-stdin"],
                   text=True, input=password+"\n", check=True, stdout=subprocess.DEVNULL)
    with socket.socket() as listener:
        listener.bind(("127.0.0.1", 0))
        address = f"127.0.0.1:{listener.getsockname()[1]}"
    origin = "http://" + address
    wrapper = work / "account-helper"
    wrapper.write_text('#!/bin/bash\nprintf "%s\\n" "$$" >> "$QD_ACCOUNT_FIXTURE_PIDS"\nexec "$QD_ACCOUNT_FIXTURE_HELPER" "$@"\n')
    wrapper.chmod(0o700)
    environment = dict(os.environ, QD_ACCOUNT_FIXTURE_PIDS=str(work / "helper-pids"),
                       QD_ACCOUNT_FIXTURE_HELPER=str(root / "QuietDeskTailnet"))
    with (work / "server.log").open("w") as log:
        process = subprocess.Popen([server, "serve", *flags, "--listen", address,
                                    "--public-url", origin, "--behind-proxy"], stdout=log, stderr=log)
        try:
            for _ in range(90):
                if process.poll() is not None:
                    raise RuntimeError("isolated account server exited")
                try:
                    with urllib.request.urlopen(origin + "/healthz", timeout=1) as health:
                        if health.status == 200:
                            break
                except OSError:
                    time.sleep(0.06)
            else:
                raise RuntimeError("isolated account server did not become ready")
            subprocess.run([checks, wrapper, work, origin, "fixture-account"], text=True,
                           input=password+"\n", check=True, env=environment)
        finally:
            if process.poll() is None:
                process.terminate()
                process.wait(timeout=9)
    log = (work / "server.log").read_text()
    if password in log or "KioqKioqKioqKioqKioqKioqKioqKioqKioqKioqKio=" in log:
        raise RuntimeError("the account fixture wrote a secret to its logs")
PYTHON


swiftc -parse-as-library -target "$(uname -m)-apple-macosx14.0" \
    -module-cache-path "$build_directory/ModuleCache" -I "$build_directory/Modules" \
    "${core_objects[@]}" Sources/QuietDesk/AppDataLocation.swift Sources/QuietDesk/KeyStore.swift \
    Sources/QuietDesk/AccountKernelProcess.swift Sources/QuietDesk/AccountRouteRunner.swift \
    AppChecks/AccountViewerChecks.swift -o "$build_directory/AccountViewerChecks"
QUIETDESK_MACOS_ACCOUNT_VIEWER_CHECK="$build_directory/AccountViewerChecks" \
    ./scripts/run-account-headscale-checks.sh --connectivity
