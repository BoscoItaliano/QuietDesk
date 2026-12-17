#!/bin/zsh
set -euo pipefail
cd "${0:A:h}"

ARCH="${1:-universal}"
if [[ "$ARCH" != "arm64" && "$ARCH" != "x86_64" && "$ARCH" != "universal" ]]; then
  print -u2 "用法: ./build-app.sh [universal|arm64|x86_64]"
  exit 1
fi

python3 scripts/check-wire-registry.py

VERSION_INFO=("${(@f)$(python3 scripts/version.py current)}")
APP_VERSION="${VERSION_INFO[1]}"
APP_BUILD="${VERSION_INFO[2]}"
BUILD_ROOT="${QUIETDESK_BUILD_DIR:-$PWD/.build}"
DIST_ROOT="${QUIETDESK_DIST_DIR:-$PWD/dist}"
BUILD_REVISION=""
if [[ -z "$(git status --porcelain --untracked-files=normal 2>/dev/null)" ]]; then
  BUILD_REVISION="$(git rev-parse --verify HEAD 2>/dev/null || true)"
fi
if [[ ! "$BUILD_REVISION" =~ '^[0-9a-f]{40}$' ]]; then BUILD_REVISION=""; fi

mkdir -p "$BUILD_ROOT/module-cache"
export CLANG_MODULE_CACHE_PATH="$BUILD_ROOT/module-cache"
export SWIFT_MODULECACHE_PATH="$BUILD_ROOT/module-cache"
if [[ "$ARCH" == "universal" ]]; then
  ARCHES=(arm64 x86_64)
else
  ARCHES=("$ARCH")
fi
BINARIES=()
TAILNET_BINARIES=()
MANAGED_BINARIES=()
for TARGET_ARCH in "${ARCHES[@]}"; do
  swift build --jobs "${QUIETDESK_SWIFT_JOBS:-2}" --product QuietDesk -c release --arch "$TARGET_ARCH" --scratch-path "$BUILD_ROOT" --disable-sandbox \
    --cache-path "$BUILD_ROOT/cache" --config-path "$BUILD_ROOT/config" --security-path "$BUILD_ROOT/security"
  BIN_DIR="$(swift build -c release --arch "$TARGET_ARCH" --show-bin-path --scratch-path "$BUILD_ROOT" --disable-sandbox \
    --cache-path "$BUILD_ROOT/cache" --config-path "$BUILD_ROOT/config" --security-path "$BUILD_ROOT/security")"
  BINARIES+=("$BIN_DIR/QuietDesk")
  GO_ARCH="$TARGET_ARCH"
  if [[ "$GO_ARCH" == "x86_64" ]]; then GO_ARCH=amd64; fi
  TAILNET_SLICE="$BIN_DIR/QuietDeskTailnet"
  CGO_ENABLED=0 GOARCH="$GO_ARCH" GOOS=darwin go -C tailnet build -mod=readonly -trimpath -buildvcs=false \
    -tags ts_omit_logtail -ldflags="-s -w" -o "${TAILNET_SLICE:A}" .
  TAILNET_BINARIES+=("$TAILNET_SLICE")
  MANAGED_SLICE="$BIN_DIR/QuietDeskManagedMac"
  CGO_ENABLED=0 GOARCH="$GO_ARCH" GOOS=darwin go -C account build -mod=readonly -trimpath -buildvcs=false \
    -ldflags="-s -w -X quietdesk/account/managed.AgentVersion=$APP_VERSION" -o "${MANAGED_SLICE:A}" ./cmd/quietdesk-managed-mac
  MANAGED_BINARIES+=("$MANAGED_SLICE")
done
APP="$DIST_ROOT/QuietDesk.app"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Helpers" "$APP/Contents/Resources"
mkdir -p "$APP/Contents/Library/LaunchDaemons"
cp "$PWD/Resources/local.quietdesk.managed-mac.plist" "$APP/Contents/Library/LaunchDaemons/"
cp "$PWD/Resources/QuietDesk.icns" "$APP/Contents/Resources/QuietDesk.icns"
cp "$PWD/Resources/DeskDeviceIllustration.jpg" "$PWD/Resources/DeskCoast.jpg" "$APP/Contents/Resources/"
cp "$PWD/Resources/Tailnet-Licenses.txt" "$APP/Contents/Resources/"
cp -R "$BIN_DIR/QuietDesk_QuietDeskCore.bundle" "$APP/Contents/Resources/"
if [[ "${#BINARIES[@]}" == "2" ]]; then
  xcrun lipo -create "${BINARIES[@]}" -output "$APP/Contents/MacOS/QuietDesk.building"
  xcrun lipo -create "${TAILNET_BINARIES[@]}" -output "$APP/Contents/Helpers/QuietDeskTailnet"
  xcrun lipo -create "${MANAGED_BINARIES[@]}" -output "$APP/Contents/Helpers/QuietDeskManagedMac"
else
  cp "${BINARIES[1]}" "$APP/Contents/MacOS/QuietDesk.building"
  cp "${TAILNET_BINARIES[1]}" "$APP/Contents/Helpers/QuietDeskTailnet"
  cp "${MANAGED_BINARIES[1]}" "$APP/Contents/Helpers/QuietDeskManagedMac"
fi
mv -f "$APP/Contents/MacOS/QuietDesk.building" "$APP/Contents/MacOS/QuietDesk"
cat > "$APP/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
  <key>CFBundleIdentifier</key><string>local.quietdesk.app</string>
  <key>CFBundleDevelopmentRegion</key><string>zh-Hans</string>
  <key>CFBundleLocalizations</key><array><string>zh-Hans</string><string>en</string></array>
  <key>UTExportedTypeDeclarations</key>
  <array>
    <dict>
      <key>UTTypeIdentifier</key><string>com.quietdesk.file-center-rows</string>
      <key>UTTypeDescription</key><string>QuietDesk File Center Row Token</string>
      <key>UTTypeConformsTo</key><array><string>public.data</string></array>
    </dict>
  </array>
  <key>CFBundleName</key><string>QuietDesk</string>
  <key>CFBundleDisplayName</key><string>QuietDesk</string>
  <key>CFBundleExecutable</key><string>QuietDesk</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleIconFile</key><string>QuietDesk.icns</string>
  <key>CFBundleShortVersionString</key><string>$APP_VERSION</string>
  <key>CFBundleVersion</key><string>$APP_BUILD</string>
  <key>QuietDeskBuildRevision</key><string>$BUILD_REVISION</string>
  <key>LSMinimumSystemVersion</key><string>14.0</string>
  <key>NSHighResolutionCapable</key><true/>
  <key>NSCameraUsageDescription</key><string>在你现场选择并批准后，向指定会话共享摄像头画面。</string>
  <key>NSMicrophoneUsageDescription</key><string>仅在你按住说话时，将麦克风语音发送给已获准的会话参与者。</string>
  <key>NSScreenCaptureUsageDescription</key><string>用于将这台 Mac 的屏幕传输到你自己的另一台 Mac。</string>
  <key>NSLocalNetworkUsageDescription</key><string>用于与你自己的另一台 Mac 建立远程桌面连接。</string>
  <key>NSInputMonitoringUsageDescription</key><string>仅在远程画面聚焦时，按你的设置处理 Caps Lock 并转发系统快捷键。</string>
  <key>NSAppleEventsUsageDescription</key><string>仅在你从已配对的控制端手动确认执行“重启电脑”或“关机”时，向系统登录窗口请求正常重启或关机。</string>
</dict></plist>
PLIST
plutil -insert QuietDeskAccountServer -string "${QUIETDESK_ACCOUNT_SERVER:-}" "$APP/Contents/Info.plist"
python3 scripts/configure-update-feed.py --plist "$APP/Contents/Info.plist"
./scripts/sign.sh "$APP"
print "已生成: $APP ($ARCH · $APP_VERSION · build $APP_BUILD)"
