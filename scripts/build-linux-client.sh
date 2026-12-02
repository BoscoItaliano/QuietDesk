#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

architecture="${1:-amd64}"
case "$architecture" in
    amd64) target=x86_64-unknown-linux-musl ;;
    arm64) target=aarch64-unknown-linux-musl ;;
    *) echo "Usage: $0 [amd64|arm64]" >&2; exit 2 ;;
esac
if [[ $# -gt 1 ]]; then
    echo "Usage: $0 [amd64|arm64]" >&2
    exit 2
fi
if ! command -v dpkg-deb >/dev/null; then
    echo "dpkg-deb is required to package the Linux client" >&2
    exit 1
fi

root="$PWD"
build="${QUIETDESK_LINUX_BUILD_DIR:-$root/work/linux-client}"
dist="${QUIETDESK_LINUX_DIST_DIR:-$root/outputs/linux-client}"
mkdir -p "$build" "$dist"
build="$(cd "$build" && pwd)"
dist="$(cd "$dist" && pwd)"
export CARGO_TARGET_DIR="${CARGO_TARGET_DIR:-$build/target}"
mkdir -p "$CARGO_TARGET_DIR"
CARGO_TARGET_DIR="$(cd "$CARGO_TARGET_DIR" && pwd)"
export SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-$(git log -1 --format=%ct 2>/dev/null || echo 0)}"
export LC_ALL=C
umask 022

channel="$(sed -n 's/^channel = "\(.*\)"/\1/p' windows/rust-toolchain.toml)"
version="$(python3 - <<'PY'
from scripts.version import ROOT, configuration

release = configuration(ROOT)
print(f"{release['version']}-{release['build']}")
PY
)"

stage="$(mktemp -d "$build/stage.XXXXXXXX")"
trap 'rm -rf -- "$stage"' EXIT
package="$stage/root"
install -d -m 0755 "$package/DEBIAN" "$package/usr/bin" "$package/usr/lib/quietdesk" "$package/usr/share/doc/quietdesk-client"

cargo "+$channel" build --manifest-path windows/Cargo.toml --locked --release --jobs 2 \
    --target "$target" --package quietdesk-linux
install -m 0755 "$CARGO_TARGET_DIR/$target/release/quietdesk" "$package/usr/bin/quietdesk"
CGO_ENABLED=0 GOOS=linux GOARCH="$architecture" go -C tailnet build -p 2 -mod=readonly -trimpath -buildvcs=false \
    -ldflags '-s -w -buildid=' -o "$package/usr/lib/quietdesk/quietdesk-account-bridge" .

cat LICENSE Resources/Tailnet-Licenses.txt windows/licenses/THIRD-PARTY-OPUS.txt \
    > "$package/usr/share/doc/quietdesk-client/copyright"
cat > "$package/DEBIAN/control" <<CONTROL
Package: quietdesk-client
Version: $version
Architecture: $architecture
Section: net
Priority: optional
Maintainer: QuietDesk
Depends: ca-certificates
Description: QuietDesk native Linux client
 Command-line account sign-in and authenticated LAN pairing check.
CONTROL
python3 - "$package" <<'PY'
import os
import sys
from pathlib import Path

root = Path(sys.argv[1])
timestamp = int(os.environ["SOURCE_DATE_EPOCH"])
for path in [root, *root.rglob("*")]:
    os.utime(path, (timestamp, timestamp))
PY

name="quietdesk-client_${version}_${architecture}.deb"
dpkg-deb --root-owner-group --uniform-compression --threads-max=1 -Zgzip -z9 --build "$package" "$stage/$name"
mv -f "$stage/$name" "$dist/$name"
(cd "$dist" && sha256sum "$name" > "$name.sha256")
printf '%s\n' "$dist/$name"
