# RWP-80 desktop system-client handoff

Open **New Connection → External Protocol** on macOS, or **New Connection → External Protocol Connection…** on Windows. Pick RDP, VNC or SSH and enter one DNS name, IPv4 address or IPv6 address. Enter a custom port in the separate port field. The defaults are 3389, 5900 and 22 respectively. The SSH username is optional. Use an ASCII DNS name or an IDN A-label and an unscoped IP address. The selected client resolves the address and owns identity checks, credential selection, prompts and disconnection. Close its window or cancel its prompt to end an attempt after handoff. A successful handoff only confirms that the local client was opened.

| Protocol | macOS | Windows |
| --- | --- | --- |
| RDP | Microsoft Windows App, or the same bundle ID of its legacy client. QuietDesk passes a private temporary connection file with the target and the server-authentication warning setting. | The system Remote Desktop Connection client (`mstsc.exe`) receives the target and uses public mode. Server-authentication policy remains with the client and OS. |
| VNC | Apple Screen Sharing receives a `vnc://` URL. | Windows opens the locally registered `vnc://` application. It must support the supplied host and port syntax and the server's authentication method. Validate each vendor and version in use. |
| SSH | Apple Terminal opens a private temporary launcher for system OpenSSH. It requires a prompt for unrecognized host keys and passes no remote command. This preserves IPv6 targets that the Terminal URL handler drops. | System OpenSSH opens in a console and requires a prompt for unrecognized host keys. The launch sets no remote command and disables running a configured local command. |

The form has no password field or credential persistence. The QuietDesk pairing code, device record, proxy and port mapping configuration are outside this direct OS-client path. There is no QuietDesk listener for the handoff. The macOS RDP file contains only the validated endpoint and the authentication setting. The macOS SSH launcher contains only the OpenSSH invocation, endpoint and optional username. Both temporary files are removed on launch error or 15 seconds after delivery, since clients can read them asynchronously. An early exit can leave a file in the user's temporary directory until system cleanup.

Reject an identity in the client if it cannot be independently verified. Classic VNC password authentication alone cannot verify the server. Use a deployment and client with a server-authentication mechanism when verified identity is required.

## RemoteApp and embedded sessions

RemoteApp requires an administrator-published application on a supported Remote Desktop Services or Azure Virtual Desktop deployment, a compatible Microsoft client, an entitled user and applicable licensing. For Windows Server RDS, check the Session Host configuration and RDS CALs. Use the administrator-provided client workspace for published resources. This handoff supports direct desktop addresses. RemoteApp single-window launch and resume, embedded protocol views, and the validation of vendor-specific client licensing or SDK distribution rights remain open.

- [Remote Desktop Connection command and public mode](https://learn.microsoft.com/windows-server/administration/windows-commands/mstsc)
- [RDP server authentication setting](https://learn.microsoft.com/en-us/azure/virtual-desktop/rdp-properties#authentication-level)
- [Apple Terminal remote connections](https://support.apple.com/en-mide/guide/terminal/trml1018/mac)
- [Apple VNC access](https://support.apple.com/guide/remote-desktop/virtual-network-computing-access-and-control-apde0dd523e/mac)
- [Windows OpenSSH client](https://learn.microsoft.com/en-us/windows/terminal/tutorials/ssh)
- [Microsoft client support for RDS](https://learn.microsoft.com/windows-server/remote/remote-desktop-services/connect-remote-desktop-services)
- [Microsoft RDS licensing guidance](https://learn.microsoft.com/en-us/troubleshoot/windows-server/remote/troubleshoot-rds-licensing-guidance)

## Acceptance and rollback

Exercise the normal connection form for each protocol in an isolated desktop instance. Cancel before opening the client and confirm the fixture sees no connection. Reopen and verify a DNS name, IP literal and custom port. Refuse the untrusted host key or certificate in the external client and confirm the fixture connection closes. Authenticate to an independently verified host and close the client session. Confirm that QuietDesk owns no listener. For macOS RDP and SSH, check the per-launch temporary directory before and after the cleanup window. Test Windows VNC against the installed vendor's URI handler and test the missing-handler path separately.

Synthetic initial protocol bytes confirm dispatch. A live authenticated session, interactive identity rejection, and RemoteApp restoration require separate acceptance. Reverting the feature commit removes the desktop entry points and associated launcher code. No data migration is required.
