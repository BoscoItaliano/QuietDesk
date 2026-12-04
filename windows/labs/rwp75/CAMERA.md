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
