# RWP-75 synthetic microphone receiver

The Windows receiver candidate sends a generated 440 Hz tone through WASAPI
to a locally selected VB-CABLE render endpoint. A separate application can
select the paired **CABLE Output** recording endpoint. The lab opens a render
client only. It ships outside QuietDesk Setup and has no session or capability
registration. Use a disposable Windows VM with a test account and physical
audio and camera passthrough disabled.

## Build and run

In a Visual Studio Developer PowerShell, from the repository root:

```powershell
New-Item -ItemType Directory -Force work/rwp75 | Out-Null
cl /nologo /std:c++17 /EHsc /W4 /MT windows/labs/rwp75/microphone.cpp /Fowork/rwp75/microphone.obj /Fework/rwp75/microphone.exe ole32.lib uuid.lib
```

1. In the VM, verify the current vendor package and install it through its
   supported installer, with Windows driver signature enforcement enabled.
   See [VB-CABLE](https://vb-audio.com/Cable/) and the
   [vendor manual](https://vb-audio.com/Cable/VBCABLE_ReferenceManual.pdf).
   Use the standard CABLE pair from the manual and keep both endpoints out of
   the system default roles. Leave other applications off CABLE Input.
2. Run `work/rwp75/microphone.exe --list`. Pass the resulting endpoint ID
   in quotes to the same executable and confirm interactively. Any render
   endpoint other than the standard vendor pair is rejected by direction and
   endpoint properties. These properties are a routing guard for the lab,
   and the guest package must independently be verified.
3. In an offline recording app or a test meeting, explicitly choose **CABLE
   Output (VB-Audio Virtual Cable)**. Check that the signal contains the tone
   and that a wrong endpoint ID produces a clear failure. Start another
   microphone process and confirm it cannot share the lab lease.
4. Press Enter on the microphone console. Recording should return to silence
   after the driver drains its own buffers. Repeat with deadline expiry,
   forced process termination, driver disablement and re-enable. Check a
   fresh run asks for confirmation. Record the application, OS build,
   architecture, driver version, and time from stop to silence.
5. Close the lab and consumer. Remove the vendor driver using its supported
   uninstaller in the guest, reboot if requested, and check that both cable
   endpoints disappear. Revert the guest snapshot.

The local lab checks are cross-compiles with the cached QuietDesk LLVM-MinGW
20261104 toolchain for Windows ARM64 and x64. Driver installation, recording
and stop timing remain Windows guest acceptance. The driver stays enumerable
while installed, including when the lab is idle. Its render path may carry
audio from other writers. Product delivery needs a signed endpoint with
exclusive and authenticated producer control plus commercial redistribution
terms, or a separate approved vendor deployment. WASAPI loopback captures
existing render audio and does not create an input device.
[Microsoft WASAPI loopback](https://learn.microsoft.com/en-us/windows/win32/coreaudio/loopback-recording)
· [Microsoft driver signing](https://learn.microsoft.com/en-us/windows-hardware/drivers/dashboard/code-signing-reqs)

## QuietDesk integration

RWP-33 already uses independent reverse voice audio with Opus and a playout
epoch in `Sources/QuietDeskCore/RemoteAudio.swift` and
`windows/core/src/audio_session.rs`. The Windows playback worker in
`windows/app/src/win/audio.rs` renders to the default console endpoint. Its
microphone worker uses the default communications capture device. Production
mapping needs its own selected source ID, separate consent and lease, and an
explicit destination endpoint sink fed by decoded PCM. Invalidation must stop
and flush that sink rather than reopen a default endpoint, and rejoining must
require new approval. The existing push-to-talk endpoint and permissions
continue to serve voice chat.
