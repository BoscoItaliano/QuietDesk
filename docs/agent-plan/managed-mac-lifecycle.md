# Managed Mac lifecycle (RWP-14)

Managed enrollment is optional. The machine service sends RWP-04 `agent` heartbeats and can relay a wake request when a local administrator has configured a LAN binding. The account owner can inspect the last server-observed state independently of the graphical session. The signed-in user's QuietDesk process owns capture, transport and input. The existing account and pairing policies still decide which connections may watch or control.

## Set up

1. An administrator installs the valid Developer ID Application build at `/Applications/QuietDesk.app` with the service resources and executable owned by root and protected from non-root writes. The registration UI checks this installation before calling Service Management. Ad hoc and self-signed builds can use the ordinary login item and sharing.
2. In **Share → Settings → Startup and Sharing → Managed Mac**, open **Account machine binding** as the signed-in owner and take the personal device UUID shown there.
3. The local administrator runs the following with the account service's HTTPS origin and personal device UUID. The optional pin is the verified HTTPS leaf certificate SHA-256 fingerprint. The tool uses the existing account kernel for certificate policy and signed machine requests.

   ```sh
   sudo /Applications/QuietDesk.app/Contents/Helpers/QuietDeskManagedMac provision HTTPS_ORIGIN DEVICE_UUID
   ```

4. Submit the printed public JSON in the binding panel. Use the version displayed after reservation to run `sudo /Applications/QuietDesk.app/Contents/Helpers/QuietDeskManagedMac prove VERSION`. Query the machine by its UUID, verify the nominated device and proved state, and confirm the binding before the reservation expires.
5. Select **Register service** and have a local administrator approve it under **System Settings → General → Login Items & Extensions**. Query to see an actual server heartbeat. The helper reports every 25 seconds and the server expires the last successful report after 90 seconds.
6. For recovery after graphical login, enable **Managed login recovery**, **Launch at login**, and **Automatically start local sharing** in the intended macOS user account. Each user controls their own opt-in. On a supported foreground session, capture preflight gates sharing and Accessibility gates remote control separately. A suspended share resumes once on permission recovery or return to the session. The operator can cancel pending recovery.

The persistent machine credential lives in a root-only directory at `/Library/Application Support/QuietDesk Managed`. The UI uses only the public reservation and the owner's existing account bridge. The daemon exposes no IPC, sends no personal credentials and makes no request for macOS permissions. A separate account server requires separate provisioning.

## Opt in to site wake relay

In **Connect → My devices**, open the site's configuration for the target and proxy and assign both confirmed machines to the same site. On iOS, the same controls are under **Devices → Account devices**. Copy the full site UUID from the proxy's site settings. On a physically stationary Mac on the intended LAN, a local administrator enables forwarding on the verified local interface:

```sh
sudo /Applications/QuietDesk.app/Contents/Helpers/QuietDeskManagedMac wake-enable SITE_UUID BSD_INTERFACE
```

The managed helper checks the saved interface name, hardware address, and single IPv4 address with prefix before each poll. Re-run local provisioning after verifying a LAN or interface change. On the target's site screen, select the same-site proxy and register the target's wired MAC address. Wake requests show the server's acceptance, proxy receipt, and independent target confirmation. Select **Cancel waiting** to revoke outstanding work. A packet already sent can still reach the target.

Use `wake-disable` with the same helper to stop local relay polling and remove the target's wake registration from its site screen. The original heartbeat configuration and manual LAN wake remain available. iOS can request wake and configure a site. Use a supported managed runtime for the proxy.

## Remove or roll back

1. Query the machine and revoke its binding as the owner. Unregister the service using **Remove service**. If approval was withdrawn, the same removal action is available from the pending state.
2. Run `sudo /Applications/QuietDesk.app/Contents/Helpers/QuietDeskManagedMac remove` to remove the local enrollment. This is safe to repeat. If owner revocation could not reach the server, the heartbeat expires within 90 seconds of the last accepted report. Retry revocation so that the server retires the identity.
3. Turn off **Managed login recovery** for each opted-in user to return to ordinary sharing behavior. The existing login and sharing preferences remain separately available. Disable and unregister the managed service before downgrading to a build without these controls. Install managed upgrades as an administrator so the protected bundle path and signing identity survive replacement.

## Platform support and acceptance

| Situation | Behavior and public platform limits | Test coverage |
| --- | --- | --- |
| Boot after the system volume is unlocked, at login window, or after logout | An approved daemon can send a machine heartbeat once the OS and network are available. It lacks WindowServer access. The graphical host waits for login. | Signed report verified over isolated loopback HTTPS. Service boot and logout pending on both architectures. |
| FileVault preboot | No QuietDesk process or heartbeat is expected before OS startup. Offline status cannot distinguish FileVault from power, network or registration issues. Apple's SSH FileVault unlock on Apple silicon requires macOS 26+, Remote Login and network. It is a separate system facility. | Official constraints. First-unlock paths pending on Intel and Apple silicon. |
| Normal login and fast user switching | The ordinary login item runs in the signed-in user's context. NSWorkspace switch notifications and the console session check trigger suspension and re-evaluation. | Simulated switched-out/returned states and single resume verified. Actual switch, logout and login pending on both architectures. |
| Ordinary lock screen | Recovery waits while the app detects a locked console. macOS exposes current graphical session information and user-switch notifications. Apple does not document a general third-party lock-state API. The managed path reuses QuietDesk's existing best-effort lock detection as a blocking signal, and disables its lock-password remote action while managed recovery is on. Protected-screen behavior is pending device acceptance. | Simulated detected-lock state only. Real lock/unlock and absence of protected frames/input pending on both architectures. |
| TCC and administrator consent | Service approval, screen capture permission and Accessibility are separate. TCC reads runtime preflight results. Screen recording must be locally authorized under system policy. | Simulated denial, revocation, view-only and cancellation verified. Actual TCC grant, revocation and restoration pending. |
| Developer ID install, approval, upgrade and removal | Service Management registers and unregisters the bundled LaunchDaemon. Administrator approval is required for eligibility, and code signature and installed path are checked before registration. | Simulated registration failure, pending approval and removal. Signed release install, approval, in-place upgrade, failure and removal pending on isolated Intel and Apple silicon systems. |

Apple documentation: [Service Management registration](https://developer.apple.com/documentation/servicemanagement/smappservice/register%28%29) · [Unregister and terminate](https://developer.apple.com/documentation/servicemanagement/smappservice/unregister%28%29) · [Daemon session limits](https://developer.apple.com/library/archive/documentation/MacOSX/Conceptual/BPSystemStartup/Chapters/DesigningDaemons.html) · [User-switch notifications](https://developer.apple.com/library/archive/documentation/MacOSX/Conceptual/BPMultipleUsers/Concepts/UserSwitchNotifications.html) · [Screen recording controls](https://support.apple.com/en-euro/guide/mac-help/mchld6aa7d23/27/mac/27) · [PPPC payload](https://support.apple.com/en-euro/guide/deployment/dep38df53c2a/1/web/1.0) · [FileVault](https://support.apple.com/en-ph/guide/security/sec8447f5049/web)

Run `scripts/run-managed-mac-checks.sh` on macOS for the isolated Swift lifecycle simulation and RWP-04 helper test. The test uses a temporary directory and local HTTPS endpoint. It can run without service registration or TCC changes.
