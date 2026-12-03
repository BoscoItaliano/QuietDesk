# Windows QuietDesk Assist host SDK v1

Build or obtain a Windows portable package following the [signed assistance package guide](assist-brand-sdk.md#build-the-windows-portable-package).

The Rust crate `quietdesk-assist-sdk` exposes `AssistanceHost::CONTRACT_VERSION` and three operations scoped to one local child, `present()`, `status()`, and `end()`. Add `windows/assist-sdk` as a path dependency from a QuietDesk source checkout and call `AssistanceHost::new` with the absolute path to `QuietDeskAssist.exe` from the verified ZIP. Keep the kernel and any signed manifest beside the executable. The SDK reads the v1 capability from the executable's PE resources before launching it. This capability indicates compatibility. Trust the package's distribution identity and keep its extracted files in a location controlled by the user or administrator.

The child opens its native window when `present()` is called. Invoke it from a user gesture in the host. Windows applies its normal focus policy. `status()` reports the panel's state as a typed enum and can return `Ready` before presentation. Both Create and Claim require actions in the native panel. Codes, identities and consent stay in that panel. The SDK sends one command byte per request and reads a bounded JSON state over inherited anonymous pipes. There is no system-wide listener or instance lookup.

`end()` requests the native close flow immediately. `Ended` acknowledges that the panel has stopped local sharing. Account-service cleanup can finish later under the guest kernel's close path and server lease. A local stop in progress can report `Stopping`. Host exit or dropping the SDK closes its own command pipe and requests the same local shutdown.

Run these synchronous calls off the host's GUI event loop. A presentation or status query that has no complete reply within four seconds returns `Unknown` and keeps the panel alive. A later call consumes the outstanding reply in order. A broken pipe or closed panel returns `Closed`. An explicit end allows up to eight seconds for its reply, then closes the pipes and returns `Closed` if it could not confirm completion. The constructor checks the SDK marker and launches the process. The application validates its brand before serving commands, so a package rejected at startup reports `Closed` on the first exchange.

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

For local acceptance builds, [download the host examples and portable packages](../../outputs/agent-roadmap/base-15ad6e35/README.md). The x64 report covers timeout recovery on the same panel, instance isolation and host process exit. Both architectures were compiled and checked from an independent Rust consumer.
