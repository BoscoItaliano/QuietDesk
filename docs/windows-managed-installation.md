# Windows managed installation

`QuietDesk-<version>-Windows-<arch>-Managed-Setup.exe` is a separate installer for administrators. Choose the native x64 or ARM64 package and verify your expected Authenticode publisher before accepting elevation. Setup uses the Windows Program Files directory and adds a **QuietDesk 受管版** Start menu entry. If elevation is declined, use the ordinary per-user setup or the portable ZIP. Those packages can coexist with the managed installation. If you also install the ordinary edition for all users in Program Files, only the installation whose executable is registered with the single `QuietDeskUnattended` service can manage it. Disable unattended access there before enabling it in the other edition. Close one desktop edition before running another in the same Windows account because they share per-user settings, saved connections, pairing data, and the local sharing port.

Open **设置 → 软件更新** in the managed edition to see the latest state from the Windows Service Control Manager (SCM). The page refreshes about every five seconds and also has **刷新状态**. In Windows Services, an administrator can stop or start **QuietDesk Managed Service**. It starts at boot and SCM attempts one restart five seconds after an unexpected process exit. A manual stop leaves it stopped until an administrator starts it or Windows next boots. SCM status reports the local service. **受管机器** shows the last server-acknowledged machine lease and the current Windows desktop status separately. The signed desktop application runs in the signed-in user's session and handles remote connections, screen capture, and input there.

### Resume the console desktop at Windows sign-in

In **本机共享 → 后台与传输**, enable **登录 Windows 后在后台启动** for the Windows user who will share the desktop. Start sharing and wait for the listening status. The next background launch for that user on that PC can restore the same sharing mode. Account-only sharing requires the original account, server and device. Stopping sharing clears that edition's consent. The ordinary and managed editions keep separate consent records and respect each other's startup registrations. Turn off startup in the previous edition before switching.

At sign-in, automatic sharing waits for the original user's unlocked console desktop and a working [Windows session notification registration](https://learn.microsoft.com/en-us/windows/win32/api/wtsapi32/nf-wtsapi32-wtsregistersessionnotification). If registration fails, the desktop app retries with a delay starting at one second and increasing to 30 seconds. Before publishing the restored listener, the app rechecks the startup registration, sharing consent and identity. If they have changed, review the settings and start sharing again. The machine service can respond to a boot check while the desktop is still unavailable.

Before uninstalling, users who enabled sign-in startup should turn it off in their own profile. The uninstaller only removes an exact registration for the managed executable in the Windows account running the uninstaller.

## Enable a machine identity

Machine identity is opt-in. Start with a managed installation running on a server that advertises managed machines. In the signed-in Windows owner's QuietDesk app, open **设置 → 软件更新 → 受管机器 → 本机设备 UUID…**. The installation administrator and the QuietDesk account owner may be different people. If machine status remains unavailable just after installation while SCM reports the service running, restart Windows so the service SID can take effect. Then retry **刷新状态**.

1. In an administrator PowerShell on this Windows machine, submit the public enrollment parameters. Use the server origin configured in the owner's app.

   ```powershell
   $machine = "$env:ProgramFiles\QuietDesk Managed\QuietDeskMachine.exe"
   & $machine provision 'https://account.example.com' '<personal-device-uuid>'
   & $machine status
   ```

   Match the returned `command` to the submitted identifier. If the account service uses a private certificate and the result requests a pin, verify the displayed SHA-256 fingerprint independently and repeat `provision` with the pin as its final argument. The service processes the request under its own low-privilege Windows token.

2. In **设置 → 软件更新 → 受管机器**, select **提交本机登记**. The signed-in account must own the nominated personal device. Transfer the returned machine UUID and version to the installation administrator. Complete the proof before the server's five-minute reservation expires.

   ```powershell
   & $machine prove '<machine-uuid>' '<reservation-version>'
   & $machine status
   ```

3. In QuietDesk, query the machine and choose **确认绑定…** after reviewing its UUID and target device in the dialog. Refresh and query again to see heartbeats from the background service. The service reports the agent role at boot roughly every 25–30 seconds once bound. The first check for owner confirmation can take up to one heartbeat interval. The local desktop row uses the existing session monitor and actual sharing listener. If it returns to a usable state, reconnect through the normal authorization flow. A background heartbeat provides presence for the owner and wake verification.

For a different owner device, give the owner the public `reservation` from `status` and use an owner client supporting [managed machine enrollment](guides/managed-devices.md). The private machine state uses machine-scope DPAPI and a DACL granting access to the service SID, administrators, and SYSTEM. See [DPAPI machine scope](https://learn.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata) and [SCM service SIDs](https://learn.microsoft.com/en-us/windows/win32/api/winsvc/ns-winsvc-service_sid_info). The administrator command directory is service-readable and admin-writable. The separate public status contains the reservation, state and server lease. The service wrapper runs the signed worker from Program Files as LocalService with its service SID. The worker has no account sign-in flow. The ordinary user application handles capture and input in the current console. Existing temporary account credentials issued by the managed app expire when that console lease ends. Persistent pairing and trusted approvals remain scoped to their original Windows user.

**停用机器身份…** asks for local Windows administrator approval. The worker removes the local identity and attempts an offline report. If the service is stopped, the request is processed on the next start before renewing the heartbeat. If the server is unreachable, the last heartbeat expires after at most 90 seconds. For permanent revocation, use **查询 → 永久撤销…** with the machine's owner account. This retires the credential on the server even when the Windows machine is offline. Revoke an old binding before enrolling a replacement for the same personal device. The user-level pairing workflow remains available according to its current per-user policy.

### Check the boot service from another personal device

Select the Windows computer on another device signed in to the same account. While the service lease is active, choose **检查开机服务** in **设备操作** on Windows, **设备工具** or **更多工具** on Mac, or the device's **更多** menu on iOS and Android. You may stop waiting locally. A new check may have to wait for the first one to expire. See the [Windows connection guide](windows.md#重启后何时可以连接).

Servers with migration 047 advertise `windowsBootCheck`. A signed request from another active device belonging to the same account can check an enrolled Windows agent. The server checks the target device, current machine binding, version and online lease. It offers a fresh random challenge to the Windows agent during its next heartbeat. The agent must sign a new report with the matching response. Only the initiating device can read the receipt. The check expires after 45 seconds. Stopping the service, losing the lease, removing the device or revoking the binding invalidates the receipt. If the old agent has no support for this check the request times out.

The check supplies no executable command, screen, Windows account name, input or credentials. It requires no inbound firewall rule. A response confirms that the enrolled boot service can communicate with the account server. Connecting to a desktop still requires an available capture source and separate authorization. Windows logon and secure desktop interaction remain unavailable through this service.

## Upgrade, remove, and return to the ordinary edition

1. Use **QuietDesk 受管版更新** in Start, or visit the official Releases page for installations that do not have this shortcut yet. Choose the signed `QuietDesk-<version>-Windows-<arch>-Managed-Setup.exe` for the Windows machine's native architecture.
2. End remote sessions and close the managed desktop in all Windows sessions. Run Setup from the signed-in user's Windows session and approve elevation with an administrator account. After Setup finishes, use the regular managed desktop shortcut. Setup retains the existing SCM registration, service account, machine enrollment and per-user profile.
3. To remove the managed edition, choose **QuietDesk 受管版** in **Installed apps** and approve the confirmation and elevation. Uninstall stops and removes the service and deletes local machine enrollment. Use the owner account to permanently revoke its server binding if appropriate. The ordinary edition can still use saved user settings and pairing data.

If [boot-time unattended access](windows-native-unattended.md) is enabled, Setup stops the `QuietDeskUnattended` service while it replaces files and starts it again afterwards. Uninstall removes that service and its `UnattendedState` directory. This path has not been exercised on a real Windows machine yet.

Setup uses Windows Authenticode trust, the signing certificate fingerprint and timestamp, and hashes of the three signed native payloads. An in-place upgrade requires the same publisher certificate as the installed payload. It accepts a higher product version and build number or an exact-version repair. Certificate rotation currently requires a planned uninstall and reinstall with the new publisher certificate and re-enrollment of the machine when needed.

On first install, Setup records the verified publisher in the machine registry during preparation. If power is lost after the folder appears and before Windows lists the uninstaller, rerun the same signed installer. Setup recognizes its interrupted directory and checks for unrelated service or identity data before resuming. [Inno Setup event order](https://jrsoftware.org/inno-setup/documentation/topic_scriptevents.htm)

Setup stages the new files and a copy of the current files on the install volume before stopping the service. It writes a recovery journal, suspends automatic service startup, and starts the new worker under the existing service identity. The service reports ready after opening protected storage. Setup also checks that the same service process remains running before it publishes the desktop executable using a same-volume replacement. A failed health check triggers rollback and restores the original service startup mode and running state. The journal covers interruption during publication or rollback. If the machine loses power while the journal is pending, the service may remain stopped until an administrator closes the desktop and reruns the signed installer. Run the same package again to recover first and retry. An installer that returns code 20 left Setup incomplete. Use its log and the `.managed-update` state to diagnose recovery before uninstalling. Do not remove a pending transaction directory by hand.

The confirmation describes the managed data deletion and personal data retention before uninstall. If a particular person also chooses to discard their own QuietDesk profile, first close every edition for that Windows account and disconnect any account or overlay connections in the app. Back up files they want to keep, including any received files under the local profile. In Explorer under their own Windows account, remove their QuietDesk folders under `%APPDATA%` and `%LOCALAPPDATA%`. This affects the ordinary, portable and managed copies that used the same profile. Repeat the choice separately for each user who requests it. The elevated uninstaller leaves all per-user profiles alone.

## Build and verify

Build both native payloads on the usual macOS Windows cross-build host.

```sh
./scripts/build-windows.sh all --with-managed-service
```

Transfer the two portable archives and the `managed-input/{x64,arm64}/` directory under the Windows build machine's distribution directory. Use the same version and build as the cross-build. Run Inno Setup 6.5 or later and Windows SDK SignTool on a Windows signing machine with the intended code-signing certificate in the current user's certificate store and its key accessible to SignTool. For a managed-only build, use the flags below. When a Windows signing runner is configured, the release workflow builds the ordinary and managed installers with the same publisher using `--signtool`, `--signer`, `--timestamp-url` and `--with-managed`. It also supplies the assistance bundle with `--assist-dir`. A run without that runner produces the ordinary installer and portable ZIP.

```powershell
python scripts/package-windows-installer.py --dist-dir outputs/windows `
  --managed-signtool '<absolute path to signtool.exe>' `
  --managed-signer '<40-digit certificate store thumbprint>' `
  --managed-timestamp-url '<HTTPS RFC 3161 timestamp service>'
```

The packaging tool verifies each payload's native PE architecture and subsystem, checks the desktop and service Windows file versions, signs the desktop, service and console worker, and checks Windows trust, timestamp presence and the pinned publisher certificate. Inno signs the setup and embedded uninstaller with the same identity. After installation in an isolated Windows test environment, verify the setup, all three installed executables and `unins000.exe` with `Get-AuthenticodeSignature` and match their signer thumbprints. Use the generated Windows SHA-256 manifest and record the build SHA alongside the results.

## Isolated Windows acceptance

Use a clean Win10/11 test environment with a pre-existing administrator and a separate standard user. Repeat on native x64 and ARM64. Keep a synthetic saved connection and pairing state in the standard user's profile.

| Test | Expected result |
| --- | --- |
| Run managed setup from the standard user's session and decline UAC | Service name remains absent from SCM. The ordinary setup and portable edition can still launch, use the synthetic profile, and open a normal user session. |
| Try a managed setup with `/DIR` targeting a user-writable directory | Setup rejects the destination before copying files or registering the service. |
| Perform the normal installation from the administrator account | The three signed executables appear under Program Files. SCM reports `WIN32_OWN_PROCESS`, automatic startup, `NT AUTHORITY\LocalService`, a quoted absolute image path, and running state. |
| Run a newer same-publisher package from the standard user's session and approve UAC | Both versions report the expected file build before and after upgrade. The same machine identity still renews, and the user's saved connection and pairing work. The Windows service retains its account, SID and startup mode. |
| Try an older version, another publisher, unsigned/extracted tampered inputs, or the other native architecture | Setup refuses the package, and the current service and desktop remain usable. Use separate fixtures for a valid but different publisher and an invalid Authenticode signature. |
| Exhaust install-volume space during candidate staging | The staging error leaves the original files and SCM state intact. Free space and rerun Setup. |
| Interrupt the isolated machine after writing the journal and during service-file replacement | After boot, rerun the same signed package. Confirm recovery from the journal before publication and verify the original profile and machine identity. Repeat with an interruption during rollback. |
| Install a test-signed worker that exits before sending readiness | Setup exits 20 and restores the previous service and worker. Verify the desktop file hash and machine enrollment remain unchanged, then install a working package. |
| Uninstall with a populated synthetic user profile | Service, managed files and local machine enrollment disappear. The ordinary app reuses the personal profile. Exercise optional profile removal as that standard user separately. |
| Query or change the service from a standard desktop session | `sc.exe query QuietDeskManaged` and the app's status refresh succeed. `sc.exe start`, `stop`, `config`, and `delete` for the service are denied. The account cannot write to Program Files or modify installed binaries. `sc.exe sdshow` from an administrator account shows interactive users get query status and administrators and SYSTEM control the service. |
| Stop using Windows Services, then start again | The app shows each actual SCM status and the manual stop stays in effect until started. The standard desktop app remains usable throughout. |
| Terminate only the service process as an administrator in the isolated environment | SCM starts a new service process once within the configured recovery window. Further failures within the reset window do not cause an endless restart loop. |
| Repeat setup while already installed, then uninstall | Setup reports a conflict. Uninstall removes the service, installed files and managed shortcut. The ordinary shortcut and portable archive still work, and the same user's synthetic profile is intact. |
| Switch accounts while the service runs | The service stays in session 0 and does not start a desktop application. Each desktop uses its own Windows user's data. |
| Enroll and confirm with a test account, then sign out and restart | The machine agent reports from session 0. The desktop remains unavailable until a user signs in and opens sharing. An interactive standard user can read public status. Opening the protected identity file or writing a command is denied. |
| Start an account connection as user A, switch to B, then return to A | The old desktop connection terminates. B's app cannot use A's temporary account grant or persistent per-user approvals. Returning to A requires a new connection and fresh authorization. |
| Revoke while the installation is offline, then start Windows | The revoked machine stays offline. In a separate enrollment, disable the machine locally and connect using the existing user-level pairing path. |

The service accepts stop and shutdown through SCM. Its status file exposes enrollment and heartbeat results separately from SCM. SCM grants status access to local interactive tokens and reserves lifecycle changes for administrators and SYSTEM. The LocalService token is limited to the traverse-check privilege used by Windows. See [Microsoft's SCM access-rights documentation](https://learn.microsoft.com/en-us/windows/win32/services/service-security-and-access-rights).

## Desktop interruption and reconnect

The desktop app grants each authenticated desktop connection a lease for its Windows logon on the active physical console. A new connection uses the existing pairing or account authorization checks and takes a fresh desktop lease. RDP sessions and unverified desktops wait. The service continues to report SCM status independently of desktop availability.

When the Windows viewer receives a final host notice it retires the previous input and picture before waiting for transport cleanup. A transient transport failure retains the existing reconnect policy. The experimental [desktop transition protocol](../protocol/DesktopTransition.md) is disabled for ordinary connections. Neither installer enables pre-sign-in control or continuation across sign-in.

| Windows observation | Screen and input | Return path |
| --- | --- | --- |
| Active console, original logon, unlocked Default desktop | The existing session permissions determine viewing and control. | A new connection starts its own capture and input state. |
| WTS lock | Retires capture, frame queues, and the current connection. A subscribed viewer can display a wait-for-unlock notice. | Unlock Windows locally, then reconnect through the original authorization path. |
| Input desktop is protected or cannot be inspected | Retires capture and the current connection. Access denied or a desktop switch can indicate local system approval. Windows does not identify the approval prompt or its outcome through these observations. | Complete or dismiss the prompt locally, or return to the ordinary desktop, then reconnect. |
| Logoff or console switches to another session | The original desktop lease is revoked. A new logon establishes its own desktop process and authorization. | The original connection cannot follow the next user's desktop. A return to the original logon requires another connection. |
| Windows ends the session for shutdown or restart | The desktop connection ends. Windows can stop the process before a notice reaches the viewer. | After boot, SCM can report the local service running. Desktop availability requires an interactive sign-in, an active QuietDesk desktop host, and fresh authorization. |
| Suspend or resume | The old capture and input state are discarded. A resume notification still requires the original eligible desktop to be confirmed. | Reconnect after the ordinary desktop becomes available. |

The host drops its logical remote key, mouse, gesture, and pending input state at interruption. If Windows has already left the ordinary desktop, physical key and mouse releases are attempted only after the original logon is verified on that desktop. Logoff and reboot can make delivery impossible. Control notices use the existing termination subscription with an optional desktop reason. A stalled transport can lose the notice, and a viewer that has not received or subscribed to Hello can see a generic disconnect. An in-flight network write can already have exposed a frame captured before the transition.

The Windows APIs used by this path are [WTS session notifications](https://learn.microsoft.com/en-us/windows/win32/termserv/wm-wtssession-change), [WTS session information](https://learn.microsoft.com/en-us/windows/win32/api/wtsapi32/ns-wtsapi32-wtsinfoex_level1_w), [input desktop inspection](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-openinputdesktop), [out-of-context WinEvent notifications](https://learn.microsoft.com/en-us/windows/desktop/api/winuser/nf-winuser-setwineventhook), [end-session messages](https://learn.microsoft.com/en-us/windows/win32/shutdown/wm-queryendsession), and [power notifications](https://learn.microsoft.com/en-us/windows/win32/power/wm-powerbroadcast). End-session messages cannot distinguish shutdown from restart. Protected desktop detection is scoped to changes observable by an ordinary user process. The release gate still needs native Win10/11 tests for UAC approve and cancel, actual key releases, A/B switching, and restart timing on x64 and ARM64. The boot heartbeat reports the machine agent independently of user sign-in. On x64 and ARM64, native acceptance also needs to verify the service SID on first install and after reboot, DPAPI recovery through a service restart, standard-user denial on private state and administrative commands, owner revocation, and the managed settings layout.

## Organization conditional access

The installed service proves machine identity and reports its lease from protected storage. Its public status supports the local enrollment UI. The desktop checks organization policy through the account helper using the signed device UUID and current sign-in generation. Local pairing data and the managed installer path do not confer organization trust.

The current Windows packages remain ineligible as hosts for mandatory organization conditional access and desktop data rules. The managed and ordinary editions share the Windows user's profile and can coexist with older executables. The separate portable assistance program uses its own access flow. The current installer does not provide a deployment boundary that can ensure every enabled entry point enforces these policies. Existing team desktop connections in organizations without these policies still require local confirmation and expire with the existing grants.

Both current desktop editions stop inbound sharing if the signed account server reports a required policy, a remembered binding becomes detached, or the signed policy lease expires. This stops the common listener's legacy pairing, saved approvals, account direct, relay/overlay, standalone file and mapping paths, including attached desktop media and active channels. The listener checks every three seconds. A profile that has received required or detached policy remembers that binding across restarts. Starting sharing again requires a fresh matching result with the policy off, and that verification expires twelve seconds after the request started. Profiles that have received neither result keep ordinary personal and team sharing behavior. Separate Windows user profiles retain independent state.

After deliberately removing the organization assignment and confirming that the Windows profile should return to personal use, sign out and close both desktop editions. If the remembered binding still blocks personal sharing, remove only `%LOCALAPPDATA%\QuietDesk\Account\managed-host-binding`. Keep saved pairing and the rest of the account folder. If the server returns a detached-policy record when that same signing device signs in again, the profile stops sharing again. Local recovery does not change the server's policy or its revoked-device records.
