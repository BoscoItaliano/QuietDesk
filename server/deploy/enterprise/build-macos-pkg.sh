#!/bin/bash
set -euo pipefail

if [[ $# != 5 ]]; then
    echo 'Usage: build-macos-pkg.sh QuietDesk.app VERSION.BUILD TEAM_ID INSTALLER_IDENTITY OUTPUT.pkg' >&2
    exit 2
fi
app=$1
version=$2
team=$3
signer=$4
output=$5
[[ $version =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ && $team =~ ^[A-Z0-9]{10}$ && $signer == "Developer ID Installer: "* && $signer == *"($team)" && $output == *.pkg ]]
[[ ! -e $output && ! -L $output ]]
plist="$app/Contents/Info.plist"
bundle_id=$(/usr/libexec/PlistBuddy -c 'Print CFBundleIdentifier' "$plist")
short=$(/usr/libexec/PlistBuddy -c 'Print CFBundleShortVersionString' "$plist")
build=$(/usr/libexec/PlistBuddy -c 'Print CFBundleVersion' "$plist")
[[ $bundle_id == local.quietdesk.app && "$short.$build" == "$version" ]]
codesign --verify --deep --strict -R="anchor apple generic and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = \"$team\"" "$app"
for binary in MacOS/QuietDesk Helpers/QuietDeskManagedMac Helpers/QuietDeskTailnet; do
    lipo "$app/Contents/$binary" -verify_arch arm64 x86_64
done

stage=$(mktemp -d "$(dirname "$output")/.quietdesk-pkg.XXXXXXXX")
trap 'rm -rf -- "$stage"' EXIT
mkdir "$stage/root"
ditto "$app" "$stage/root/QuietDesk.app"
pkgbuild --analyze --root "$stage/root" "$stage/components.plist"
/usr/libexec/PlistBuddy -c 'Set :0:BundleIsRelocatable false' -c 'Set :0:BundleIsVersionChecked true' "$stage/components.plist"
pkgbuild --root "$stage/root" --component-plist "$stage/components.plist" --install-location /Applications \
    --identifier local.quietdesk.enterprise --version "$version" --ownership recommended "$stage/payload.pkg"
productbuild --package "$stage/payload.pkg" --sign "$signer" --timestamp "$stage/final.pkg"
pkgutil --check-signature "$stage/final.pkg"
mv -n "$stage/final.pkg" "$output"
[[ ! -e "$stage/final.pkg" ]]
