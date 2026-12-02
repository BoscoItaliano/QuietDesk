# Windows managed installation

`QuietDesk-<version>-Windows-<arch>-Managed-Setup.exe` is a separate installer for administrators. Choose the native x64 or ARM64 package and verify your expected Authenticode publisher before accepting elevation. Setup uses the Windows Program Files directory and adds a **QuietDesk 受管版** Start menu entry. If elevation is declined, use the ordinary per-user setup or the portable ZIP. Those packages can coexist with the managed installation. Close one desktop edition before running another in the same Windows account because they share per-user settings, saved connections, pairing data, and the local sharing port.

Open **设置 → 软件更新** in the managed edition to see the latest state from the Windows Service Control Manager (SCM). The page refreshes about every five seconds and also has **刷新状态**. In Windows Services, an administrator can stop or start **QuietDesk Managed Service**. It starts at boot and SCM attempts one restart five seconds after an unexpected process exit. A manual stop leaves it stopped until an administrator starts it or Windows next boots. A successful service start only indicates that the local service is running. The signed desktop application runs in the signed-in user's session and handles remote connections, screen capture, and input there.

## Upgrade, remove, and return to the ordinary edition

1. Close the managed desktop application. In **Installed apps**, uninstall **QuietDesk 受管版** using an administrator account. The uninstaller disables the service, waits for it to stop, and deletes its SCM registration before removing the installed files.
2. Install the next managed package, or launch the ordinary edition from its separate shortcut or portable ZIP. The existing profile still contains the user's settings, connection history and pairing information.

The service registration entry resolves its image beneath the system Program Files known folder and rejects redirected components. Setup refuses an existing managed directory or same-name service. This keeps an unknown registration or existing files from being adopted or overwritten. Uninstall the existing managed version before replacing it. If configuration or removal fails, check the setup log and Windows Services. A setup that copied the files but could not configure the service exits with code 20. A failed uninstall keeps the installed files. If the service remains registered after failure, an administrator can inspect its path and account and retry the uninstall once the conflict is resolved. Keep personal data in the user's profile when removing a partial installation.

## Build and verify

Build both native payloads on the usual macOS Windows cross-build host.

```sh
./scripts/build-windows.sh all --with-managed-service
```

Transfer the two portable archives and `managed-input/{x64,arm64}/QuietDeskManagedService.exe` under the Windows build machine's distribution directory. Use the same version and build as the cross-build. Run Inno Setup 6 and Windows SDK SignTool on a Windows signing machine with the intended code-signing certificate in the current user's certificate store and its key accessible to SignTool. The existing Windows release flow continues to produce ordinary packages.

```powershell
python scripts/package-windows-installer.py --dist-dir outputs/windows `
  --managed-signtool '<absolute path to signtool.exe>' `
  --managed-signer '<40-digit certificate store thumbprint>' `
  --managed-timestamp-url '<HTTPS RFC 3161 timestamp service>'
```

The packaging tool verifies each payload's native PE architecture, GUI subsystem and Windows file version, signs copies of both components, and checks Windows trust, timestamp presence and the pinned publisher certificate. Inno signs the setup and embedded uninstaller with the same identity. After installation in an isolated Windows test environment, verify the setup, both installed executables and `unins000.exe` with `Get-AuthenticodeSignature` and match their signer thumbprints. Use the generated Windows SHA-256 manifest and record the build SHA alongside the results.

## Isolated Windows acceptance

Use a clean Win10/11 test environment with a pre-existing administrator and a separate standard user. Repeat on native x64 and ARM64. Keep a synthetic saved connection and pairing state in the standard user's profile.

| Test | Expected result |
| --- | --- |
| Run managed setup from the standard user's session and decline UAC | Service name remains absent from SCM. The ordinary setup and portable edition can still launch, use the synthetic profile, and open a normal user session. |
| Try a managed setup with `/DIR` targeting a user-writable directory | Setup rejects the destination before copying files or registering the service. |
| Perform the normal installation from the administrator account | Signed files appear under Program Files. SCM reports `WIN32_OWN_PROCESS`, automatic startup, `NT AUTHORITY\LocalService`, a quoted absolute image path, and running state. |
| Query or change the service from a standard desktop session | `sc.exe query QuietDeskManaged` and the app's status refresh succeed. `sc.exe start`, `stop`, `config`, and `delete` for the service are denied. The account cannot write to Program Files or modify installed binaries. `sc.exe sdshow` from an administrator account shows interactive users get query status and administrators and SYSTEM control the service. |
| Stop using Windows Services, then start again | The app shows each actual SCM status and the manual stop stays in effect until started. The standard desktop app remains usable throughout. |
| Terminate only the service process as an administrator in the isolated environment | SCM starts a new service process once within the configured recovery window. Further failures within the reset window do not cause an endless restart loop. |
| Repeat setup while already installed, then uninstall | Setup reports a conflict. Uninstall removes the service, installed files and managed shortcut. The ordinary shortcut and portable archive still work, and the same user's synthetic profile is intact. |
| Switch accounts while the service runs | The service stays in session 0 and does not start a desktop application. Each desktop uses its own Windows user's data. |

The service accepts stop and shutdown through SCM. Its only externally readable data is SCM lifecycle status. SCM grants status access to local interactive tokens and reserves lifecycle changes for administrators and SYSTEM. The LocalService token is limited to the traverse-check privilege used by Windows. See [Microsoft's SCM access-rights documentation](https://learn.microsoft.com/en-us/windows/win32/services/service-security-and-access-rights).
