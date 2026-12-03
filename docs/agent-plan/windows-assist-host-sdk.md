# Windows QuietDesk Assist host SDK v1

Build or obtain a Windows portable package following the [signed assistance package guide](assist-brand-sdk.md#build-the-windows-portable-package).

The Rust crate `quietdesk-assist-sdk` exposes `AssistanceHost::CONTRACT_VERSION` and three operations scoped to one local child, `present()`, `status()`, and `end()`. Add `windows/assist-sdk` as a path dependency from a QuietDesk source checkout and call `AssistanceHost::new` with the absolute path to `QuietDeskAssist.exe` from the verified ZIP. Keep the kernel and any signed manifest beside the executable. The SDK reads the v1 capability from the executable's PE resources before launching it. This capability indicates compatibility. Trust the package's distribution identity and keep its extracted files in a location controlled by the user or administrator.

The child opens its native window when `present()` is called. Invoke it from a user gesture in the host. Windows applies its normal focus policy. `status()` reports the panel's state as a typed enum and can return `Ready` before presentation. Both Create and Claim require actions in the native panel. Codes, identities and consent stay in that panel. The SDK sends one command byte per request and reads a bounded JSON state over inherited anonymous pipes. There is no system-wide listener or instance lookup.

`end()` requests the native close flow and acknowledges `Ended` when that panel's active work has stopped. Host exit or dropping the SDK closes the command pipe, which requests the same close flow. Broken pipes, a closed panel and replies that time out are reported as `Closed`. Allow up to four seconds per request and run the synchronous SDK calls off a host GUI event loop. Network cleanup uses the guest kernel's existing close path and server-side lease.

#### Run the Windows example

Extract a local package into an isolated directory. If you have the example binary, run it from PowerShell with the path to the extracted GUI executable.

```powershell
.\assist-host.exe C:\isolated\QuietDeskAssist.exe
```

To build and run the example from source, start at the repository root with the pinned Rust toolchain.

```powershell
Set-Location windows
cargo run --locked -p quietdesk-assist-sdk --example assist-host -- C:\isolated\QuietDeskAssist.exe
```

1. Enter `S` twice. Both replies should be `Ready`, with the panel still hidden. Enter `P` twice and check that one panel opens.
2. With a disposable account service and synthetic technician, use the panel to create or claim an invitation. Enter `S` to observe `Waiting` or `Confirmation`. A branded package displays both the organization and technician for local verification. Refuse in the panel and observe `Denied` before the panel closes.
3. Repeat with a new panel. As soon as it reaches confirmation, enter `E` and check that it closes. Repeat by terminating the example from its own console. Verify closure at the service or expiry under the existing lease.
4. Point the example at a pre-v1 executable and expect `IncompatibleApplication` before a window opens. Launch a valid `QuietDeskAssist.exe` directly to check standalone operation.
