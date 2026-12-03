# RWP-75 synthetic camera receiver

The Windows receiver candidate publishes the Microsoft Windows-Camera sample's
`SimpleMediaSource` through Media Foundation. It supplies the sample's
synthetic activation kind and no hardware source. The camera has current-user
access and session lifetime. The lab waits for its exact symbolic link to
appear in Media Foundation and checks for withdrawal after explicit removal.
The application that consumes the picture opens the device separately.

## Build and run

Use a disposable Windows 11 VM with a test account and with physical camera
and microphone passthrough disabled. Use a Windows 11 SDK. For the sample's
native build, follow the
[requirements and MSI instructions at the pinned sample revision](https://github.com/microsoft/Windows-Camera/tree/626f8b19c5f367602f2e89c6b314573d3776c9df/Samples/VirtualCamera).
Install only the media source from the sample's supported installer in the
guest and keep the guest's normal security and privacy policies. The lab
resolves the supported system API from System32 and uses the sample's fixed
COM class. If the guest policy requires a signed media source package, use
the required signing path and record the signer before installation.

In a Visual Studio Developer PowerShell, from the repository root:

```powershell
New-Item -ItemType Directory -Force work/rwp75 | Out-Null
cl /nologo /std:c++17 /EHsc /W4 /MT /DNTDDI_VERSION=0x0A00000B windows/labs/rwp75/camera.cpp /Fowork/rwp75/camera.obj /Fework/rwp75/camera.exe mf.lib mfplat.lib mfuuid.lib ole32.lib uuid.lib
work/rwp75/camera.exe
```

1. Start the camera lab and confirm at the console. A second camera process
   must fail to acquire its lease. Before approval, the camera should be
   absent from the application.
2. In a test meeting or an offline app with video input selection, choose
   **QuietDesk RWP-75 Synthetic Camera (Windows Virtual Camera)**, using the
   guest's localized suffix if applicable. Verify the Microsoft sample's
   moving test pattern. For microphone selection use
   [the companion lab](MICROPHONE.md). Run both consoles concurrently.
3. Stop the camera with Enter and check that video ends and its device
   disappears while the audio tone remains. Restart the camera, stop the
   microphone, and check that video continues. Also test deadline expiry
   and forced termination independently. Reopen the device picker between
   checks if it caches devices. Verify denial with the guest's webcam
   permission disabled, then restore the initial guest setting.
4. Record the application and version, guest OS build and architecture,
   media-source revision and signer, audio driver version, device-list
   results, time to stop, and whether the consumer retains the last frame.
   Recheck both resources after reboot and fresh opt-in.
5. Close the labs, uninstall the sample MSI and vendor driver through their
   guest uninstallers, and revert the VM snapshot.

Microsoft documents the Windows API, its privacy enforcement and the
session lifetime. Frame Server hosts the source separately from the
interactive application.
[MFCreateVirtualCamera](https://learn.microsoft.com/en-us/windows/win32/api/mfvirtualcamera/nf-mfvirtualcamera-mfcreatevirtualcamera)
· [IMFVirtualCamera](https://learn.microsoft.com/en-us/windows/win32/api/mfvirtualcamera/nn-mfvirtualcamera-imfvirtualcamera)
· [Frame Server custom media source](https://learn.microsoft.com/en-us/windows-hardware/drivers/stream/frame-server-custom-media-source)

## Build evidence and product boundary

Both tools compiled and linked for x64 and ARM64 with LLVM-MinGW 20261104 on
Apple silicon. The camera used the Windows SDK interface header from
[Microsoft win32metadata](https://github.com/microsoft/win32metadata/blob/d31cac6680cadbaf39045301128048baccec92d2/generation/WinSDK/RecompiledIdlHeaders/um/mfvirtualcamera.h)
with `NTDDI_VERSION=0x0A00000B`. Guest enumeration, consumption, privacy
refusal, forced-exit cleanup, actual camera and microphone capture and signed
installation require separate acceptance. No VM or host device installation
was performed for the build evidence.

RWP-40 currently feeds approved camera frames from the controlled Mac to a
QuietDesk viewer, with its own backpressure and stop handling. There is no
published contract for the opposite source or a system sink. To enable
production mapping, use separate negotiated capabilities and per-device leases
bound to the authenticated session. Require a selected physical source and
local approval before OS capture, as well as separate receiver approval
before publishing. Revoke both ends of one device on stop, failure, hot
unplug, permission loss, lease timeout or session end. Keep the other device
independent. Use a distribution-ready Frame Server source with authenticated
and bounded ingress and a fail-closed producer lease; a fresh session needs
a fresh device choice and approval. RWP-16 supplies the app signing paths.
The Frame Server source, audio endpoint package and their install and removal
procedures need their own validation.

For a macOS receiver, Core Media I/O Camera Extensions can expose a camera to
AVFoundation consumers. An embedded extension needs the app's System
Extension and App Groups entitlements and activation through the system's
approval flow. Core Audio provides an Audio Server Driver Plug-in route for
virtual audio on macOS. AudioDriverKit is a separate driver-extension path
with provisioning and entitlement requirements. The existing RWP-16 Mac
signing pipeline establishes the application identity. Each added target
would still need its own signing, install, upgrade and uninstall acceptance
with the normal system policy on Apple silicon and Intel.
[Core Media I/O camera extensions](https://developer.apple.com/documentation/CoreMediaIO/creating-a-camera-extension-with-core-media-i-o)
· [Core Audio virtual device](https://developer.apple.com/documentation/coreaudio/creating-an-audio-server-driver-plug-in)
· [AudioDriverKit driver requirements](https://developer.apple.com/documentation/AudioDriverKit/creating-an-audio-device-driver)

The labs sit outside the QuietDesk build and installers. They accept
synthetic inputs only and have no transport, physical capture picker,
distributed approval, or production capability flag. To back out the source
changes, revert the camera lab commit and then the microphone lab commit.
