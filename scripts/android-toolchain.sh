#!/bin/bash
# Sourced by Android build/check scripts: configures pinned Android NDK r27c, CMake, OpenJDK 21, and Android SDK tools.
ndk_release=r27c
ndk_archive="android-ndk-$ndk_release-darwin.zip"
ndk_sha256=8c5685457c58a88527367d46d3f14e8c727d962c39f85344cff0c0768a73c3b7
toolchain_root="${QUIETDESK_ANDROID_TOOLCHAIN_DIR:-$PWD/work/toolchains}"
ndk_directory="${ANDROID_NDK_HOME:-$toolchain_root/android-ndk-$ndk_release}"

if [[ "$(uname -s)" != Darwin ]]; then
    echo "scripts/android-toolchain.sh currently configures the macOS Android NDK bundle." >&2
    return 1 2>/dev/null || exit 1
fi

if [[ ! -x "$ndk_directory/toolchains/llvm/prebuilt/darwin-x86_64/bin/aarch64-linux-android29-clang" ]]; then
    mkdir -p "$toolchain_root"
    curl -sSL --fail -o "$toolchain_root/$ndk_archive.part" \
        "https://dl.google.com/android/repository/$ndk_archive"
    echo "$ndk_sha256  $toolchain_root/$ndk_archive.part" | shasum -a 256 -c - >/dev/null
    mv "$toolchain_root/$ndk_archive.part" "$toolchain_root/$ndk_archive"
    ditto -x -k "$toolchain_root/$ndk_archive" "$toolchain_root"
fi

cmake_bin="$(QUIETDESK_WINDOWS_TOOLCHAIN_DIR="$toolchain_root" bash scripts/windows-cmake.sh)" || return 1
ndk_bin="$ndk_directory/toolchains/llvm/prebuilt/darwin-x86_64/bin"

if [[ -d "/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home" ]]; then
    export JAVA_HOME="${JAVA_HOME:-/opt/homebrew/opt/openjdk@21/libexec/openjdk.jdk/Contents/Home}"
    export PATH="$JAVA_HOME/bin:$PATH"
fi

export ANDROID_HOME="${ANDROID_HOME:-$HOME/Library/Android/sdk}"
export ANDROID_NDK_HOME="$ndk_directory"
export ANDROID_NDK_ROOT="$ndk_directory"
export PATH="$ndk_bin:$cmake_bin:$PATH"

export CARGO_TARGET_AARCH64_LINUX_ANDROID_LINKER="$ndk_bin/aarch64-linux-android29-clang"
export CC_aarch64_linux_android="$ndk_bin/aarch64-linux-android29-clang"
export CXX_aarch64_linux_android="$ndk_bin/aarch64-linux-android29-clang++"
export AR_aarch64_linux_android="$ndk_bin/llvm-ar"
export RANLIB_aarch64_linux_android="$ndk_bin/llvm-ranlib"
export CFLAGS_aarch64_linux_android="-DOPUS_ARM_MAY_HAVE_NEON_INTR -DOPUS_ARM_MAY_HAVE_NEON"
export CARGO_TARGET_AARCH64_LINUX_ANDROID_RUSTFLAGS="-C link-arg=-Wl,-z,max-page-size=16384"

export CARGO_TARGET_X86_64_LINUX_ANDROID_LINKER="$ndk_bin/x86_64-linux-android29-clang"
export CC_x86_64_linux_android="$ndk_bin/x86_64-linux-android29-clang"
export CXX_x86_64_linux_android="$ndk_bin/x86_64-linux-android29-clang++"
export AR_x86_64_linux_android="$ndk_bin/llvm-ar"
export RANLIB_x86_64_linux_android="$ndk_bin/llvm-ranlib"
export CARGO_TARGET_X86_64_LINUX_ANDROID_RUSTFLAGS="-C link-arg=-Wl,-z,max-page-size=16384"

export CARGO_TARGET_DIR="${QUIETDESK_ANDROID_TARGET_DIR:-$PWD/work/android-build/target}"
mkdir -p "$CARGO_TARGET_DIR"

rust_channel="$(sed -n 's/^channel = "\(.*\)"/\1/p' windows/rust-toolchain.toml)"
installed_targets="$(rustup target list --installed --toolchain "$rust_channel" 2>/dev/null || true)"
for rust_target in aarch64-linux-android x86_64-linux-android; do
    if ! grep -qx "$rust_target" <<< "$installed_targets"; then
        rustup target add --toolchain "$rust_channel" "$rust_target" >/dev/null 2>&1
    fi
done
