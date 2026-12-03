# RWP-98 强验证、受管设备访问与数据外发规则

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-50](RWP-50.md)、[RWP-51](RWP-51.md)。

**仓库入口**　`server/internal/auth`、`server/internal/accounts`、`account/kernel`、`server/internal/web`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 在现有 TOTP/设备批准上补选配 passkey/安全密钥、移动端本人确认、空闲锁定和敏感操作再次验证；按方向/内容类型约束文件与剪贴板，提供恢复途径。

## 专项验收

1. 冒名设备、重放挑战及丢失钥匙不能获得额外权限；同一文件从拖放、剪贴板和文件中心走相同授权，策略收紧影响已开会话。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Managed desktop policy operation

Open **My organizations → Delegation and approvals → Desktop verification and data transfer**.
An owner or administrator can save or clear the organization-wide switches with a fresh TOTP from
**Account security**. This advances the policy revision. Existing desktop grants and conditional
approvals must be reissued after a change.

When viewer verification is enabled, sign in to the same organization console, enter the target
machine ID and the UUID of the viewer's own signed installation, and verify with a new TOTP or an
allowed passkey. The grant is scoped to
that account, signing key, organization, bound machine, machine version and desktop action. It can be
issued once within five minutes, while the browser sign-in remains valid. Grant lifetime remains
capped at two minutes. Verifying a different target on the same viewer installation replaces the
previous verification and ends any desktop grant that depends on it. Delegated users still need
their existing approval and allowed source network. The on-site host prompt and local permissions
continue to apply.

| Action | macOS enforcement point |
| --- | --- |
| Text and PNG clipboard, either direction | Session permissions for legacy manual text requests, plus the clipboard transport's incoming manifest and begin, outgoing manifest and payload checks |
| Clipboard files and drag and drop, either direction | The same clipboard transport rules, applied before a file offer or file payload starts |
| Independent file center and port mappings | The managed host rejects those channels while any rule is active, including with previously approved credentials |
| QuietDesk recording consent | The host omits the recording permission and declines recording requests when restricted |
| QuietDesk PDF printing and other standalone desktop tools | The organization desktop channel does not register the print and standalone tool handlers |

System screenshots, system or external recording and printing, viewer frame copying, and data copied
through arbitrary applications inside a remotely controlled desktop are outside these controls.
Mobile approval notifications remain outside this implementation.

A managed installation polls its binding. At the next successful update it removes personal
channels when managed-only access becomes required. Already accepted organization sessions recheck
their signed grants every two seconds and close when their policy, binding or verification is no
longer valid. Policy-protected grants require online rechecks. Policy activation requires compatible
assigned hosts and grants require compatible endpoints. The capability exchange establishes protocol
support for supported QuietDesk installations. It does not attest the remote operating system or
arbitrary client binaries.

For recovery, use the existing account recovery codes to sign in and replace the authenticator,
then submit a new live TOTP for subsequent policy edits or desktop verification. A second
organization manager with TOTP can clear all switches from the same page. Use the current server to
clear the rules before a server binary downgrade. After a database restore, users must verify again
and obtain fresh grants. Rules retained in the restored snapshot remain active.


## Managed macOS desktop inactivity lock

An organization owner or administrator can set a 15–60 second inactivity timeout in **Delegation
and approvals → Desktop verification and data transfer**. The default is off. Saving requires a
fresh TOTP and advances the existing policy revision. Assigned hosts and connecting viewers must
advertise idle lock support. Screen wall access to a device with this policy requires opening a
desktop session instead.

The host starts an independent monotonic timer for each accepted desktop. Only authorized remote
keyboard or pointer input renews that timer. Watching a desktop, leaving a window in the foreground,
receiving frames, and activity in other sessions do not renew it. At the deadline QuietDesk blocks
the session’s input and sensitive transfers and covers the viewer’s canvas. The host displays why
the session is locked. The viewer can open the prefilled organization console directly from its
lock screen.

Complete a fresh TOTP or an allowed passkey ceremony while the grant is active. The host consumes
the proof once and rechecks local sharing authorization, the signed grant, current policy and
applicable delegation. The same window resumes when those checks pass. A cancelled authenticator
prompt leaves the session locked and allows another attempt. Revocation, disconnect, and expiry
require a new connection. The original two-minute grant ceiling still applies. A new connection
requires a new grant and onsite approval. The lock is scoped to QuietDesk and uses no macOS screen
lock or mobile approval notification. Local emergency administrator and authenticator recovery paths
remain available.

## Passkey re-verification

The account server uses the DNS hostname of its configured public HTTPS URL as the WebAuthn RP ID
and accepts the configured origin including its port. IP-only public URLs continue to use TOTP.
Use a secure browser with WebAuthn JSON serialization support for enrollment and verification.

1. Sign in and open **Account security → Passkeys**. With TOTP enabled, enter a name and a fresh
   code, then complete the browser authenticator prompt. Each account can register up to ten keys
   at the configured RP. Account security lists the keys and their registration times.
2. In **My organizations → Delegation and approvals → Desktop verification and data transfer**,
   enable viewer verification and allow passkeys, then save with a fresh TOTP. This option applies
   to that organization and defaults to off.
3. On the same page, enter the desktop target and the viewer installation UUID, then choose
   **Use passkey**. Keep that browser session active. This completes the existing one-time
   desktop verification. The passkey assertion itself expires after two minutes and is consumed
   before verification, including on failure. If the browser prompt is cancelled, start again.
4. Use **Account security → Passkeys** and a fresh TOTP to revoke a lost or retired key. Any
   desktop verification and dependent grants from that key become invalid. A new installation
   needs its own desktop verification. A replacement authenticator can be enrolled using TOTP.

Password login, the local emergency administrator, TOTP step-up, and account recovery codes use
their existing paths. On account disable, pending passkey challenges and passkey desktop proofs
are invalidated. Re-enabling the account requires a fresh ceremony. Deletion removes the account's
credentials. Database restore removes saved passkeys and pending challenges from the restored
database so a previously revoked key cannot return. Sign in with the existing recovery path and
enroll again. Use TOTP to turn off passkey verification for an organization.

The isolated software fixture uses a synthetic HTTPS RP and an in-process P-256 authenticator in
`TestWebPasskeyDesktopReverification`. It covers enrollment, RP and origin, user presence and
verification, account and organization binding, one-time challenge and grant behavior, cancellation,
device replacement, disable behavior, revocation, and account deletion. Platform
authenticators, external security keys, and authenticator synchronization require device validation.
Migration 040 follows RWP-99 migration 039. The upgrade and restore regressions cover the consecutive 038 → 039 → 040 path and direct 039 → 040 upgrade. Earlier server binaries require a compatible pre-upgrade
database snapshot to roll back schema 040.

Windows host deployment remains ineligible for these data rules and idle lock. If the signed host-policy endpoint reports required policy to a current Windows desktop, the listener closes sharing. Windows retains its existing site-approved team desktop for organizations without these rules. See [Windows managed installation](../../windows-managed-installation.md#organization-conditional-access).
