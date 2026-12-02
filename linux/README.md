# QuietDesk for Linux

The native command-line client supports account sign-in and an authenticated LAN pairing check. It uses the shared Rust protocol and the existing Go account bridge. Account records identify the device as Linux. The package installs the client and its per-user account helper.

## Build a Debian package

Use the Rust version pinned in `windows/rust-toolchain.toml` and the Go toolchain declared by `tailnet/go.mod`. The build also needs Python 3, Perl, Make, CMake, dpkg-deb (Debian 12 or equivalent), and a C toolchain targeting Linux musl. On an amd64 Debian/Ubuntu build host, install the system prerequisites:

```sh
sudo apt install build-essential cmake musl-tools perl python3 dpkg-dev
channel="$(sed -n 's/^channel = "\(.*\)"/\1/p' windows/rust-toolchain.toml)"
rustup toolchain install "$channel" --profile minimal
rustup target add --toolchain "$channel" x86_64-unknown-linux-musl
export CC_x86_64_unknown_linux_musl=musl-gcc
export CARGO_TARGET_X86_64_UNKNOWN_LINUX_MUSL_LINKER=musl-gcc
./scripts/build-linux-client.sh amd64
```

The package and its SHA-256 checksum go into `outputs/linux-client/`. Use `SOURCE_DATE_EPOCH` to set a fixed package timestamp. The default is the source commit timestamp, or zero when building from an archive without Git metadata. Byte-for-byte comparison also depends on the compiler versions, dependency cache paths, and build directory. The package builder normalizes archive ownership and timestamps. For an arm64 build, select `arm64`, install the `aarch64-unknown-linux-musl` Rust target, and configure its matching compiler and linker.

## Install and use

```sh
sudo apt install ./outputs/linux-client/quietdesk-client_VERSION-BUILD_amd64.deb
quietdesk --version
quietdesk --help
quietdesk account server https://your-account-server.example
```

For a private certificate, verify its SHA-256 fingerprint with the administrator and supply it as the second argument to `quietdesk account server` when prompted. Account login requires the server version that accepts Linux devices. The updated server keeps older clients' directory and event synchronization compatible by omitting Linux records from responses that lack the Linux opt-in. A pending Linux account sign-in can be approved from the account web console or a client with Linux account support.

Supply the password and optional TOTP code as separate stdin lines. For example, in Bash:

```bash
read -rsp 'Account password: ' password; printf '\n'
read -rsp 'TOTP (if required): ' totp; printf '\n'
printf '%s\n%s\n' "$password" "$totp" | quietdesk account login USERNAME
unset password totp
quietdesk account status
```

The account kernel controls the approval deadline. The client allows two minutes for sign-in when approval is unnecessary. The command reports the account kernel's terminal login result. It uses an independent state directory under `$XDG_STATE_HOME/quietdesk` or `~/.local/state/quietdesk` and holds a lock while operating on it. The directory contains both encrypted account state and its local key, protected by the user directory and file permissions. Run the client as the same unprivileged user across upgrades.

LAN probe works without an account or Internet access. Supply the host address and pairing port from QuietDesk and pipe the pairing code.

```bash
read -rsp 'Pairing code: ' pairing; printf '\n'
printf '%s\n' "$pairing" | quietdesk lan probe 192.168.1.10 9999
unset pairing
```

The LAN command authenticates with the existing TLS pairing protocol, validates the host's first application message, and prints the name and dimensions reported by the host. Video presentation, X11 and Wayland integration, capture, and input are deferred to later cards.

To upgrade, install the newer `.deb` with APT. To roll back, reinstall the previous package with `apt install --allow-downgrades ./previous-package.deb`. Sign out using `quietdesk account logout` before removing the package if the account session should end. `sudo apt remove quietdesk-client` removes the packaged files. APT leaves user-owned account state in place so reinstalling can recover it. The Linux server and relay packages have separate binaries and paths.

From a source checkout, run `./scripts/run-linux-client-checks.sh /usr/bin/quietdesk` to exercise certificate pinning, login rejection, successful sign-in, persistence across invocations, and logout with an isolated local account service. The Rust test `cli_authenticates_and_reads_the_frozen_swift_legacy_hello` checks the LAN entry with a loopback TLS peer and the existing Swift wire fixture. Set `QUIETDESK_LAN_CHECK_CLIENT=/usr/bin/quietdesk` when running the test against an installed binary.
