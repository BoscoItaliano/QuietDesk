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
machine ID, the UUID of the viewer's own signed installation, and a new TOTP. The grant is scoped to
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
No passkey, physical security key, mobile approval notification or inactivity-based desktop lock is
provided by this change.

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
and obtain fresh grants. Rules retained in the restored snapshot remain active. No schema migration
is used.
