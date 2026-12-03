#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/.."

arch="${1:-x64}"
case "$arch" in
    x64) assist_target=x86_64-pc-windows-gnullvm; go_arch=amd64; machine=x86-64 ;;
    arm64) assist_target=aarch64-pc-windows-gnullvm; go_arch=arm64; machine=Aarch64 ;;
    *) echo "Usage: $0 [x64|arm64]" >&2; exit 2 ;;
esac

manifest="${QUIETDESK_ASSIST_BRAND_MANIFEST:-}"
trust="${QUIETDESK_ASSIST_BRAND_TRUST:-}"
if [[ -n "$manifest" || -n "$trust" ]]; then
    if [[ "$manifest" != /* || "$trust" != /* || ! -s "$manifest" || ! -s "$trust" ]]; then
        echo "Provide absolute paths to both the signed assistance manifest and organization trust." >&2
        exit 2
    fi
fi

source scripts/windows-toolchain.sh
version="${QUIETDESK_VERSION:-$(python3 scripts/version.py current | head -1)}"
output="${QUIETDESK_WINDOWS_ASSIST_DIST_DIR:-$PWD/outputs/windows-assist}"
mkdir -p "$output" work
output="$(cd "$output" && pwd)"
stage="$(mktemp -d "$PWD/work/windows-assist.XXXXXX")"
trap 'rm -rf "$stage"' EXIT

(cd windows && cargo build --locked --release --target "$assist_target" -p quietdesk-app --features portable-assistance --bin QuietDeskAssist)
cp "$CARGO_TARGET_DIR/$assist_target/release/QuietDeskAssist.exe" "$stage/"
(cd account && CGO_ENABLED=0 GOOS=windows GOARCH="$go_arch" go build -trimpath -ldflags="-s -w" -o "$stage/QuietDeskAssistKernel.exe" ./cmd/quietdesk-assist-guest)
file "$stage/QuietDeskAssist.exe" | grep -q "PE32+ executable (GUI) $machine"
file "$stage/QuietDeskAssistKernel.exe" | grep -q "PE32+ executable (console) $machine"
cp LICENSE windows/licenses/THIRD-PARTY-OPUS.txt account/THIRD-PARTY.md "$stage/"
files=(QuietDeskAssist.exe QuietDeskAssistKernel.exe LICENSE THIRD-PARTY-OPUS.txt THIRD-PARTY.md)
if [[ -n "$manifest" ]]; then
    cp "$manifest" "$stage/assist-brand.json"
    files+=(assist-brand.json)
fi
archive="$output/QuietDesk-Assist-$version-Windows-$arch.zip"
rm -f "$archive"
(cd "$stage" && zip -q -X "$archive" "${files[@]}")
unzip -tq "$archive"
(cd "$output" && shasum -a 256 "$(basename "$archive")" | tee "$(basename "$archive").sha256")
