# Managed QuietDesk deployment

Use an existing Intune, domain Group Policy, or macOS MDM assignment for devices the organization administers. Maintain two independent checks for each assignment: OS package installation and QuietDesk organization enrollment. The package contains only software. Join requests have their own protected delivery path after installation and machine binding.

## Windows

1. Build the architecture-specific **Managed Setup** with the existing Authenticode flags in `scripts/package-windows-installer.py`. The release workflow builds managed installers when a Windows signing runner is configured. Select the matching signed asset from that release, or follow the [managed signing procedure](../../../docs/windows-managed-installation.md#build-and-verify). Use the same expected publisher as the existing managed installation. Record the Setup SHA-256 and the four-part Windows file version.
2. For Intune, wrap the managed Setup and [install-windows.ps1](install-windows.ps1) as a Win32 application using Microsoft's Content Prep Tool. Use **System** install behavior and target matching x64 or ARM64 devices. Example install command (substitute the assigned metadata):

   ```powershell
   powershell.exe -NoProfile -File .\install-windows.ps1 -Setup .\QuietDesk-VERSION-Windows-x64-Managed-Setup.exe -Signer PUBLISHER_THUMBPRINT -Sha256 SETUP_SHA256 -Version 0.7.69.129
   ```

   Use a 64-bit file-version detection rule on `%ProgramFiles%\QuietDesk Managed\QuietDesk-Managed.exe` with the assigned version or newer. Keep the install return code separately. For GPO, run the same wrapper as a computer startup script for authorized computers in the target OU or security group. Use an administrator-controlled distribution location and an execution policy appropriate to the site, including script signing where required. The wrapper checks the existing file first so subsequent startups can skip Setup.
3. Confirm the machine worker and service through the existing managed lifecycle. Reuse the same installation path on upgrade. The actual server-side managed-machine proof and organization receipt are separate inventory signals.

[Microsoft Win32 packaging](https://learn.microsoft.com/en-us/intune/app-management/deployment/create-win32-package) · [Intune assignment and detection](https://learn.microsoft.com/en-us/intune/app-management/deployment/add-win32)

## macOS

1. Build the existing Universal Developer ID Application bundle. Verify the Developer ID Application signature on the app and its nested code. The package builder checks the team ID and both architectures of the main executable, QuietDeskManagedMac and QuietDeskTailnet. Wrap the bundle on a signing machine using the same Apple team and its **Developer ID Installer** identity.

   ```sh
   ./server/deploy/enterprise/build-macos-pkg.sh \
     /path/to/QuietDesk.app 0.7.69.129 TEAMID1234 \
     'Developer ID Installer: Organization Name (TEAMID1234)' /path/to/QuietDesk.pkg
   ```

   Notarize the final PKG using the organization's configured `notarytool` profile, staple and validate it, then verify `pkgutil --check-signature` and `spctl --assess --type install --verbose`. Compute SHA-256 after stapling. The builder wraps the existing bundle without install scripts and uses the fixed `/Applications/QuietDesk.app` destination.
2. Upload the PKG to the MDM. [Command](macos-mdm-command.plist) and [HTTPS manifest](macos-mdm-manifest.plist) samples show the device-channel assignment. Replace the placeholders and restrict the assignment to the intended macOS 14 or later devices. `Acknowledged` reports MDM parameter validation. Confirm the installed app's identifier, signed version/build and package receipt through inventory before sending the enrollment request. On supported supervised devices whose MDM uses declarative package management, use its package assignment and actual status reporting with the package identifier and version (`local.quietdesk.enterprise` and the four-part package version).
3. Provision and prove the machine identity, and register/approve the bundled helper using the [managed Mac lifecycle](../../../docs/guides/managed-devices.md). MDM can assign the signed package. Service approval, per-user login recovery and sharing settings, actual screen recording and Accessibility authorization, and the organization's authorization to start sessions remain separate. Verify each permission through its real OS state.

[Apple package distribution](https://support.apple.com/en-afri/guide/deployment/dep873c25ac4/web) · [Enterprise install command](https://developer.apple.com/documentation/devicemanagement/install-enterprise-application-command) · [Installer signing and notarization](https://developer.apple.com/documentation/security/resolving-common-notarization-issues)

## Join the organization

1. Verify the targeted machine's bound ID and binding version using the [managed Mac guide](../../../docs/guides/managed-devices.md) or [Windows enrollment guide](../../../docs/windows-managed-installation.md#enable-a-machine-identity). The owning device has to be active. If setting up a new machine, complete the existing reservation, signed proof and owner's confirmation first. The machine's QuietDesk account is already an active member of the organization.
2. As an organization owner or administrator, open **组织 → 设备入组**. Copy the target group ID from **设备组** and the custodian's member ID from **成员**. Set the intended device count (1–1000) and lifetime (1–1440 minutes). Start with one approved machine and issue new short-lived invites for the next groups after checking both OS and server receipts. The same invite may be shared only with the intended batch and custodian. The server keeps a digest and displays the secret on the issue response.
3. Through an existing authenticated device-scoped secret distribution channel, assemble the following JSON for each machine using its actual detected install version/build. The values below are placeholders. The helper signs the request with its existing machine credential for the account server configured during local provisioning. The install version is reported by the administrator's inventory check, alongside the proof of possession of the machine key.

   ```json
   {
     "inviteId": "INVITE_UUID",
     "organizationId": "ORGANIZATION_UUID",
     "groupId": "GROUP_UUID",
     "machineId": "BOUND_MACHINE_UUID",
     "machineVersion": 1,
     "installVersion": "0.7.69.129",
     "code": "INVITE_SECRET_FROM_PROTECTED_CHANNEL"
   }
   ```

4. Create the file atomically as `deployment.json` in the platform-specific control directory below. Have the endpoint management system write the file into this directory with its restricted ACL and rename it into place. On macOS use a root-owned temporary file with mode `0600` created in the same root-only directory. Keep the JSON off installer media, manifests, GPO/SYSVOL, command arguments, transcripts and MDM console logs. Operators who collect logs should collect only the result below.
5. Poll the local result, keeping package-install and join results distinct. Compare the receipt's organization, group, machine ID, invitation ID and installed version against the assignment. Check the machine in the organization inventory and the `organization.enroll-machine` audit event. The receipt records enrollment-time policy sources, versions and effective options. Sessions continue to resolve the current access policy through RWP-50.

| Platform | Control directory | Local result |
| --- | --- | --- |
| Windows | `%ProgramFiles%\QuietDesk Managed\MachineState\Control` | As administrator, run `QuietDeskMachine.exe deployment-status` from the signed installation. Its result is stored in the restricted `MachineState\Private` directory. |
| macOS | `/Library/Application Support/QuietDesk Managed` | As administrator, run `/Applications/QuietDesk.app/Contents/Helpers/QuietDeskManagedMac deployment-status`. The result is stored in the root-only state directory. |

## Retry, revoke and recover

- A disconnect leaves the staged request and a `pending` local result. The worker retries about every 25 seconds while running. A stopped/unapproved service or missing machine binding may produce no result. Check the service, binding and staged file on that target. Re-delivery of the same successful invite returns or retains the original receipt, including after a lost response. A new package install version should be checked in OS inventory after an upgrade. The existing join receipt is historical.
- For `rejected`, remove the staged file and compare the targeted machine, account, organization, group, invite state and validity with inventory. Issue a fresh invitation after correcting the cause. Remove the protected file once the response is reconciled. Dispose of any delivery copies using the endpoint management platform's retention controls.
- Revoke an open invite in **设备入组** to stop further redemptions. Remove already enrolled machines from **组织 → 设备** if their organization access should end. A recorded receipt cannot restore an assignment after removal. Retire a compromised machine binding as its owner, and re-prove a replacement identity before issuing another invite. Local receipts record past outcomes. Use current server inventory to confirm access was removed.
- A failed rollout should stop at its current batch. Revoke open invites and withdraw assignments. On Windows use the existing managed Setup transaction's rollback and status. An older version is refused by Setup as a normal update. On Mac, follow the managed lifecycle's removal procedure before rolling back the app bundle. Keep per-user records and keys in their existing locations. Preserve machine state for an in-place retry with the same identity. Explicit service uninstall or removal of the protected identity requires rebinding. For an older account-server binary, restoring the pre-migration database backup also rewinds subsequent account changes. Quiesce writes and use the existing database recovery process if that binary rollback is necessary.

## Acceptance scope

Loopback HTTP uses ephemeral accounts, two organizations, synthetic signed requests and private temporary install-state directories. The isolated tests exercise scope mismatch, proof of possession, retry and receipt recovery, concurrent exhaustion, expiry, revocation, release, audit redaction, and organization policy snapshot. The macOS helper uses a temporary HTTPS test server. The Windows worker's shared runtime uses an isolated state directory, with the platform's DPAPI call substituted by fixture storage. The macOS package check uses a previously built Universal test app with ad hoc signatures, an unsigned outer test PKG and native extraction and tamper checks. It does not install the package.

Before rollout, exercise an Intune/GPO System startup and repeat install on clean x64/ARM64 Windows endpoints, including Authenticode trust, SCM, actual DPAPI/ACLs and package failure recovery. Use enrolled Intel and Apple silicon Macs to verify real Developer ID Installer trust, notarization and stapling, MDM result and package replacement, actual service approval, login and TCC. Test the endpoint-management secret delivery and OS inventory on both platforms. Treat these as separate gates before broad assignment.

## QuietDesk managed Windows rollouts

Use **Organization → Managed Updates** to approve one native-architecture QuietDesk Windows Managed Setup and select devices in one group. Devices must have a current RWP-53 enrollment receipt. This workflow uses the existing managed-service heartbeat for online status and the existing signed Setup for installation. Each device still requires a local administrator to open Setup in an interactive session. Bootstrap the worker with the RWP-53 installer before using this workflow. The candidate Setup must include the signed Managed Setup product description produced by the current installer source.

1. Use the organization's trusted release catalog and verify the complete Authenticode signature, timestamp, native architecture, SHA-256 and four-part file version of the Managed Setup. Obtain the local trusted publisher thumbprint independently of the rollout. Approve those exact values, the devices, one pilot and the UTC window on the organization page. Approve separate plans for distinct Setup packages.
2. Use the organization's existing protected distribution channel to stage the approved file as `%ProgramFiles%\QuietDesk Managed\MachineState\Control\rollout-<ROLLOUT_UUID>.exe`. Keep the original Control ACL. On each target an administrator runs the local [update-windows.ps1](update-windows.ps1) helper from a trusted location in a no-profile elevated Windows PowerShell session.

   ```powershell
   .\update-windows.ps1 -Rollout ROLLOUT_UUID -TrustedSigner LOCAL_PUBLISHER_THUMBPRINT
   ```

   Preflight checks the timestamped publisher, approved checksum, exact signed package version, native architecture and currently installed signed version. Any failed preflight stops the plan. A request for an online device reaches the worker through the protected Control directory and uses the existing machine signing key.
3. Add `-Install` to perform preflight again and request a one-time permit. Start within the maintenance window while the device is online, the device's wave is open and the plan has no unresolved install. The wrapper opens the interactive Setup with automatic system reboot disabled. Plan for a managed service restart and use a separate approved reboot if Windows requires one.
4. Check the pilot's receipt and the actual managed service and application before opening the next batch. The service allocates up to ten targets per batch after the pilot and issues one permit at a time. An offline device stays pending, can be skipped when advancing its batch and can resume in the same window. The pilot must complete before any expansion. Unresolved installs halt further permits and failures stop the plan. Stop an active plan to withdraw future permits. A permit already delivered can open Setup until its short deadline, and a running installer may finish after the stop or the window.

### Recover the endpoint

- Run the helper again after a connection failure to retransmit a locally recorded result. If the console says that the outcome is uncertain, inspect the Setup log, managed service and signed installed app before reporting. A confirmed success needs the exact approved published version. If Setup never opened, was canceled, failed, or left recovery pending, report failure. From elevated PowerShell use the installed signed worker and the same approved metadata.

  ```powershell
  & "$env:ProgramFiles\QuietDesk Managed\QuietDeskMachine.exe" update ROLLOUT_UUID succeeded VERSION SHA256 SIGNER
  ```

  Use `failed` in place of `succeeded` for a verified failure. Keep any interrupted journal until the result is reconciled. A stopped plan continues to accept the completion of a previously issued permit while the device remains assigned.
- If Setup failed during file replacement, check its transaction log. Setup attempts to restore the prior binaries and service state. When recovery is pending, rerun the same trusted Managed Setup locally following the existing Windows managed installation recovery procedure. Validate the service and preserve `MachineState` and user data. A successful committed update has no managed downgrade operation. Use the organization's evaluated endpoint recovery procedure or approve a corrected newer build.
- On the server, stop active plans before rolling back the feature. An older account server needs the pre-033 database backup through the existing offline restore procedure. That restore also rewinds account changes made since the backup.

Before production use, validate actual Authenticode and timestamp trust, interactive Setup and cancellation, service restarts, result recovery and the reboot behavior on isolated enrolled x64 and ARM64 Windows machines. The repository's synthetic tests exercise approvals, device scope, maintenance windows, failure and deduplication against temporary tenants and directories.
