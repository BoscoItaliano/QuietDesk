# RWP-82 条件访问、MSP 客户隔离与限时审批

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-48](RWP-48.md)、[RWP-50](RWP-50.md)。

**仓库入口**　`server/internal/accounts`、`server/internal/devices`、`account/kernel`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 建租户委派域、资源组、时间窗口、设备可信度与审批期限。
2. 明确受管资产上直连/配对也执行本机政策；显示决策理由并记录策略版本。

## 专项验收

1. MSP 技术员管理 A 而不能检索 B；离职、审批到期、会话中撤权和离线策略过期均可复验；个人设备保持个人策略。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Delegated access operation and recovery

- In **My organizations**, select the customer, then **Delegation and approvals**. A customer owner or administrator assigns one device group to a technician account and registered signing device, with an allowed CIDR and absolute UTC window. The technician can switch among their own customers and request one desktop connection to a device in the assigned group. The customer reviews the target, account, device, source, deadline and policy revision before approving or rejecting it.
- The native team-device route and grant use the source observed by the account server and the device's authenticated signing identity. Configure the existing trusted-proxy boundary before using source conditions behind a proxy. Each approval is consumed when the grant is issued. The host still requires local confirmation, applies the combined organization, group and machine policy, and checks the existing short lease. Host rechecks validate authorization, policy revisions and deadlines. The source check applies to signed viewer ingress at route lookup and grant issue. An unreachable server leaves an already-accepted session bounded by its original local deadline.
- Disabling the account, revoking the registered signing device, revoking a customer delegation, or revoking an approval stops delegated access. A previously disabled account needs a new delegation. Account and device trust in this flow comes from active registration and the pinned signing key. The **Managed host conditional access** switch under **Delegation and approvals** requires an approved team desktop grant even for a manager. The target still prompts for local confirmation. Enabling or disabling the switch advances the authorization and policy revisions. Existing approvals and grants need to be reissued. Approval requests continue to use the delegated technician flow.
- Migration 031 upgrades schema 030 in place and keeps existing grants. The account server takes its normal pre-upgrade backup. For a server rollback, stop the service, retain a verified schema-031 backup, and restore the pre-upgrade schema-030 snapshot with the store restore command and the matching master key before starting the earlier binary. The earlier binary cannot open schema 031. Data written after the pre-upgrade snapshot is present in the retained 031 backup. A schema-031 restore revokes restored delegation, pending or approved requests and linked grants in the staged database. Reissue access after verifying the restored customer scope. Existing personal sign-in and emergency administrator routes are unchanged.

- On a compatible macOS installation, join the organization from **Team devices** and start desktop sharing locally. The host reads the policy for its signed installation every three seconds. Once a managed policy is known, its local verification expires after twelve seconds. Enabling strict access ends historical desktop, file, and mapping channels and closes browser sharing. Legacy pairing, saved manual approvals, account-direct credentials, independent files and port mappings cannot join a strict host. The normal local confirmation and grant lease still apply to the team desktop route.
- A managed binding is retained across sign-out, server changes, and client restarts until the installation receives a matching policy or someone deliberately clears the local binding after signing out. Following organizational removal, the server keeps a record for the original installation. Use **Clear local managed binding** after confirming that the installation should return to personal service. Re-enrollment is required to resume organization-managed access.
- The console rejects enabling mandatory access when an assigned target lacks the managed host capability and rejects adding such targets while the policy is active. Windows and Android host combinations still lack this capability. Any compatible viewer that supports the organization grant path can use a strict macOS host. This control applies to the enrolled QuietDesk installation. Other software and outdated standalone application copies are outside its enforcement.
- The host policy uses the existing settings storage, managed machine bindings, and organization revisions on schema 031.

## Windows host eligibility

The current Windows desktop listener checks the signed account-device policy and shuts down its desktop, files, mapping and media channels if a required policy is returned or a remembered required or detached binding cannot be revalidated. The Windows client continues to advertise its existing onsite-approved team desktop path for ordinary organization use. Windows deployments remain ineligible for mandatory conditional access because the installer cannot enforce it across older side-by-side editions and the independent temporary-assistance entry point. See [Windows managed installation](../../windows-managed-installation.md#organization-conditional-access) for binding recovery and profile scope.
