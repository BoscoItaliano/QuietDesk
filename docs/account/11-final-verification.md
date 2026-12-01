# 11 账号体系最终核对

[账号规范](README.md) · [原始需求](01-requirements.md) · [安全规范](08-security.md) · [构建与检查记录](../../BUILD-AND-CHECKS.md)

已交付表示具备对应实现及列出的验证。现场条件另列。WP-20、WP-31、WP-37 及 WP-38 至 WP-43 的合并、冻结版本和运行证据保留在构建记录。

## 需求核对

| 编号 | 核验项目 | 状态 | 实现与验证 |
| --- | --- | --- | --- |
| R-ACC-01 | 三种注册与邮箱验证 | 已交付 | 关闭注册为默认值。邀请与公开注册要求验邮箱。`TestWebRegistrationInvitationVerificationAndPrivateRecovery`、`TestOpenRegistrationRejectsUnverifiedAndLimitsSameIP`。 |
| R-ACC-02 | 用户名和邮箱 | 已交付 | [账号服务](../../server/internal/accounts/service.go)规范化输入并使用唯一约束。关闭注册可不填邮箱。`TestAccountEmailPoliciesAndPasswordRevocation`。 |
| R-ACC-03 | 密码强度与存储 | 已交付 | `server/internal/auth` 校验 8–128 字符、账号相等及弱口令表，保存 Argon2id 哈希。WP-03 注册、改密与认证检查。 |
| R-ACC-04 | TOTP、恢复码和强制策略 | 已交付 | `TestTOTPAndRecoveryCodeAreSingleUse`、`TestForcedTwoFactorPolicyRestrictsWebAndNewDeviceLogin`。网页启用后生成十枚一次性恢复码。 |
| R-ACC-05 | 密码、登录链接、扫码和设备码 | 已交付 | `TestRealAccountServerThreeLoginsDirectoryRevocationAndPasswordChange`、`TestWebOneTimeLinkAndEnrollmentQR`。WP-20 Android 相册模拟器及 iOS 回环，实体相机见 AC-01。 |
| R-ACC-06 | 保存地址、内置默认值、证书固定 | 已交付 | 链接自带地址与可选指纹，构建支持 `QUIETDESK_ACCOUNT_SERVER`。`TestPinOffersUnknownAuthorityOnlyAndRejectsRotation` 及四端登录。 |
| R-ACC-07 | 签名设备请求 | 已交付 | `account/wire/request.go` 和 `server/internal/auth/guard.go`。设备私钥签名，公开入口按接口规范分流，登录引导凭据短期有效。`TestPasswordLoginKeepsDeviceIdentityAndEnforcesSignedIngress`。 |
| R-ACC-08 | 在线设备的新登录提醒 | 已交付 | 签名事件与账号页显示名称、平台和时间。`TestEventRecipientsHistoryAndPollingDeadlines`。WP-40 邮件为独立的可选通道。 |
| R-ACC-09 | 改密或重置使登记失效 | 已交付 | 认证代次及设备凭据失效。`TestWebTOTPRecoveryAndPasswordChangeRevokesDevices`、`TestAccountEmailPoliciesAndPasswordRevocation`。 |
| R-ACC-10 | 退出时清理账号状态 | 已交付 | `TestLogoutWithoutNetworkCleansOnlyAccountState`、`TestRelayConfigsRefreshAndLogoutClearMemory` 与 WP-20 手动记录和配置回归。 |
| R-ACC-11 | 从已登录设备或网页移除设备 | 已交付 | 网页和签名入口共用撤销语义。`TestRemovalDeliversTerminalEventAndRejectsNextSignedRequest`、WP-20 四端撤销。 |
| R-ACC-12 | 网页个人中心、一次性免密入口 | 已交付 | `TestWebOneTimeLinkAndEnrollmentQR`、`TestWebRegistrationInvitationVerificationAndPrivateRecovery` 与 WP-32 个人线路。 |
| R-DEV-01 | 自动登记、证书、入网、目录 | 已交付 | `TestRealAccountServerThreeLoginsDirectoryRevocationAndPasswordChange`、`TestRealHeadscaleAccountConnectivity`。 |
| R-DEV-02 | 九位唯一 ID 与显示 | 已交付 | [设备服务](../../server/internal/devices/devices.go)分配，四端分组显示。`TestPasswordLoginKeepsDeviceIdentityAndEnforcesSignedIngress` 验证再次登录保留身份。 |
| R-DEV-03 | 系统默认名称、重命名、长度 | 已交付 | [四端设计](07-clients.md)使用系统设备元数据，服务端校验最长 64 字符。WP-04 目录与 WP-11 原生重命名。 |
| R-DEV-04 | 真实在线和可连接状态 | 已交付 | `TestPresenceDirectoryAndRevisionFollowOnlineTransitions`、`TestDeviceReenrollmentCannotReusePreviousPresence`。四端呈现共享、最近在线与升级状态。 |
| R-DEV-05 | 优先级与回退选路 | 已交付 | `TestAccountRoutesPreferLANAndRequireOnlineVerifiedPeer`、`TestRealHeadscalePersonalConnectivity`、`TestRealMacAccountViewer` 及 WP-31 票据回退。已验证身份后拒绝与可重试网络错误分别处理。 |
| R-DEV-06 | 记录合并与本机凭据保留 | 已交付 | `TestNativeRecordIdentityFollowsThePrivateDirectoryAndSuppressesConflicts` 与 WP-20 四端。使用有效账号身份及原生设备标识匹配。 |
| R-DEV-07 | 默认 10 台和可配上限 | 已交付 | [设备登记](../../server/internal/devices/devices.go)、后台账号设备数设置与 WP-03 超限登记检查。 |
| R-DEV-08 | 证书期限及自动续期 | 已交付 | [内核维护](../../account/kernel/maintenance.go)在剩余不足一半时续期，后台支持 1–30 天。WP-07 模拟时钟、WP-06 设置检查。 |
| R-LINE-01 | 默认公共网与账号隔离 | 已交付 | `TestRealHeadscaleAccountConnectivity` 覆盖真实目录与组网视图隔离，服务端在独立 Headscale 用户下登记。 |
| R-LINE-02 | 多实例、上限、分配和容量 | 已交付 | `TestAssignmentCapacityAndHealth`、`TestOpsConsoleProtectsDrainAndRetentionActions`、`TestRealHeadscaleInstanceMigration`。分配持续到管理员显式迁移。 |
| R-LINE-03 | 账号和手动节点相互独立 | 已交付 | [账号节点控制器](../../tailnet/internal/accountnode/controller.go)独立状态目录，WP-20/33/36 的退出和手动配置回归。 |
| R-LINE-04 | 自动入网与密钥更新 | 已交付 | `TestLineAssignmentSharingAndNodeLifecycle`、`TestEnrollmentCooldownFailureBackoffAndLegacyOrigin` 和真实 Headscale 重新登记。 |
| R-LINE-05 | 个人线路三种接入 | 已交付 | `TestRealHeadscalePersonalConnectivity` 验证三种真实 Headscale 接入。官方托管与共享走 HTTPS 合成接口，实际官方 Tailscale 账号待验。 |
| R-LINE-06 | 两类个人线路各一条 | 已交付 | `TestPersonalEnrollmentCombinations`、库表唯一约束和网页配置检查。 |
| R-LINE-07 | 每台设备启停、移动前后台 | 已交付 | WP-33/34/35 原生状态与 WP-37 真实个人→公共回退。Android 被控前台服务运行时保持内核前台，见 [07 § 7](07-clients.md)。 |
| R-LINE-08 | 按账号关闭公共或个人线路 | 已交付 | `TestHeadscaleRequiresMatchingInstanceAndPublicNetworkPermission`、`TestOwnRelayConfigsOnWebAndSignedDevices` 和 WP-37 签名检查。 |
| R-LINE-09 | 自托管中继同步 | 已交付 | Mac、Windows、iOS 和 Android 都可使用账号同步的接入码节点。Windows `1235b5e` 通过真实中继与 Wine 验证，覆盖证书指纹、配对拒绝和删除配置后断开。 |
| R-SAME-01 | 同账号、共享、允许直连 | 已交付 | `TestSignedServerDirectoryGatesAccountExchanges`，WP-13/17/18 真实监听、关闭直连和拒绝未共享。 |
| R-SAME-02 | 登录说明与确认默认状态 | 已交付 | 四端展示直连说明。默认开放直连、无需每次确认。WP-11/13/17/18 原生界面及确认回归。 |
| R-SAME-03 | 完整作用域、文件和映射 | 已交付 | Mac、Windows、iOS 和 Android 可发起同账号独立文件连接和端口映射，Mac、Windows 和 Android 可作被控。Windows Wine 验证签名账号上传下载 SHA-256、目标批准、TCP 回显和撤销。Swift／Rust 回环与 Android 模拟器验证文件目录和传输。实现见 `dd82f1e`、`0eb9c01`、`0c23272`。 |
| R-SAME-04 | 无手动配对码共享 | 已交付 | `AccountDeskHostChecks`、Windows Wine 及 Android 无配对码被控。手动入口显示待配置。 |
| R-SAME-05 | 十秒撤销和离线证书期限 | 已交付 | `TestRemovalDeliversTerminalEventAndRejectsNextSignedRequest`、WP-20 Mac 监听、Windows Wine、Android 撤销，包含重复移除及证书到期拒绝。 |
| R-SAME-06 | 服务停机后依有效证书连接 | 已交付 | WP-20 真实隔离停机、既有传输及有效证书的 LAN QDAX。WP-37 另验公共线路停机及个人线路回退。 |
| R-SAME-07 | 登录、共享和权限独立 | 已交付 | WP-13/18 显式共享和 Android 录屏确认。原有用户设置的启动偏好继续生效。实体录屏和键鼠权限待验。 |
| R-SAME-08 | 对旧被控提示升级或手动配对 | 已交付 | WP-20 等效旧 TLS-only 被控拒绝账号前缀后，手动接入仍通过。目录升级状态及 Swift/Rust 握手检查。 |
| R-ID-01 | 两端登录与登录入口 | 已交付 | 签名设备准入、被控在线与账号许可由 Go 核实。WP-31/41 的四端入口登录提示和关闭回归。 |
| R-ID-02 | ID 与验证码的显示、复制及刷新 | 已交付 | WP-26/28/29 三端设置和刷新检查，界面预览使用合成数据。 |
| R-ID-03 | 验证、换码与固定口令的设置 | 已交付 | `TestIDVerificationModesAndStorage`、`TestIDRotationDoesNotDisruptExistingCredentialSessions` 和 WP-41 最低策略。 |
| R-ID-04 | 牵线、QDAX、凭据、桌面 | 已交付 | `TestKernelsCompleteIDSessionWithLiveServiceAndRelay`、WP-31 的原生 QDPT 与合成画面。 |
| R-ID-05 | 验证码及固定密码端到端保护 | 已交付 | `TestViewerWithholdsProofWhenHostHelloFails`、`TestExchangeFrameTamperingAndExpiry`。线路服务只处理会话元数据。 |
| R-ID-06 | 换码锁定、限制查找和尝试次数 | 已交付 | `TestIDFailuresRotateAndEscalateLockThenResetOnSuccess`、`TestIDLockDetailsRequireASignedIncomingOffer`、`TestSessionAttemptQuotasDoNotDependOnTargetExistence`。 |
| R-ID-07 | 仅桌面作用域与接收确认 | 已交付 | WP-26/28/29 和 WP-31 验证桌面 QDPT，拒绝独立文件与映射，沿用会话内数据和确认配置。 |
| R-ID-08 | 被控授予及撤销长期信任 | 已交付 | Mac、Windows 和 Android 可在本机确认后授予或撤销长期桌面凭据，四端主控可使用。Android `f8223a3` 在隔离模拟器中验证了 AndroidKeyStore、被控服务重启后的新会话、在线撤销及再次连接拒绝。 |
| R-ID-09 | 同实例临时授权及票据中继 | 已交付 | `TestRealHeadscaleSessionGrants`、`TestHeadscaleGrantOrderCapacityTimeoutAndStartup` 和 WP-31 跨网互通。 |
| R-ID-10 | 非同账号会话结束后锁屏 | 已交付 | Mac 和 Windows 有能力时显示，默认关闭。WP-26 合成锁屏及 WP-29 Wine。实体操作待验。 |
| R-ID-11 | 保存设备 ID 与有条件免码 | 已交付 | 四端 `qd:` 记录。WP-27/28/29/31 实测新会话、授信撤销及重新要求口令。 |
| R-ADM-01 | 首次向导和公共网接入 | 已交付 | `TestWebSetupRoleFencesAndSecurityHeaders`、`check-server-docker.py` 验证首次超管、自检、证书及重复部署。 |
| R-ADM-02 | 账号、角色、权限和设备数 | 已交付 | WP-06/30/32 管理检查，`TestDeleteAccountClearsCiphertextAndMigratingTopology`。 |
| R-ADM-03 | 设备检索、下线和移除 | 已交付 | `server/internal/web/admin.go` 的设备列表与操作，WP-06 网页保护和 WP-20/38 撤销。 |
| R-ADM-04 | 公共网配置和健康 | 已交付 | WP-05/22/42 的自检、加密 API Key 和后台到期日、容量、隔离策略、节点和孤儿清理。过期管理密钥停止新分配。 |
| R-ADM-05 | 中继证书、管理和启动参数 | 已交付 | `TestWebPhaseTwoRelayRolesAndKeyRotation`、WP-39 节点健康及中继配置。 |
| R-ADM-06 | 注册、邮件、凭据和最低策略 | 已交付 | `TestWebMailConfigurationEncryptsPasswordAndEnablesPublicRegistration`、`TestIDSecurityPolicyWebRolesAndActiveDeviceNotification`、`TestLiveHostSecurityPolicyReachesTwoSignedKernels`。 |
| R-ADM-07 | 审计、连接元数据、保留期 | 已交付 | `TestWebPhaseTwoSessionVisibilityFilteringAndAdministrativeWithdrawal`、`TestRetentionPreservesRecentCredentialsAndTheEventWatermark`。默认 90 天。 |
| R-ADM-08 | 普通用户个人中心 | 已交付 | WP-06/32/40 验证本账号的设备、口令、两步验证、二维码、批准和个人线路权限。 |
| R-OPS-01 | 入口多维限流及工作量证明 | 已交付 | `TestRegistrationLimitsNormalizedUsernameAndMailboxWithoutCrossCharging`、`TestRecoveryLimitsSourceAndNormalizedMailboxIndependently`、`TestDeviceCodeLimitsVerifiedRequesterKeyAndActualApproverAccount`。登录退避覆盖同一入口。 |
| R-OPS-02 | 指数退避和邮箱验证码 | 已交付 | `TestLoginFailureResponseAndExponentialBackoff`、[邮件认证](../../server/internal/accounts/email.go)的 10 分钟与五次尝试，WP-03 邮件生命周期。 |
| R-OPS-03 | Headscale 出站守卫 | 已交付 | `server/internal/outbound` 逐地址校验、固定拨号和响应预算。管理员精确 IP/CIDR 例外见 [08 § 5](08-security.md#5-服务端出站请求)。 |
| R-OPS-04 | ID 配额、权威失败计数 | 已交付 | `TestConcurrentQuotaAndAuthenticatedFailureSuspension`、`TestPhaseTwoAutoSuspensionFromKernelProofs`。 |
| R-OPS-05 | 封禁、滥用面板和举报 | 已交付 | `TestAccountBanDeliversSignedOutAndDeletesPublicNodesBeforeExpiry`、`TestReportsRequireAnOwnedVisitAndShareDurableQuota`、WP-38 签名 curl、WP-41 被控来访举报。 |
| R-OPS-06 | 中继限速和每日用量上限 | 已交付 | `TestRelayUsageSignatureReplayIdempotenceAndNextDayQuota`、WP-39 真实限速 TCP 合成画面与[容量记录](10-capacity.md)。 |
| R-OPS-07 | 后台与客户端的不可用状态 | 已交付 | 公共容量与中继不可用在后台、线路卡片及连接结果核对。四端账号页可显示邮件服务未配置。公开状态只报告配置是否可用，并兼容缺省字段。配置前后、状态未知及敏感值不外泄已验证，见 `3cc62ee`。 |
| R-COMPAT-01 | 未登录的本机流程 | 已交付 | WP-20/31/37 四端配对、邀请与手动连接回归。公开服务入口按现有安全规则执行。 |
| R-COMPAT-02 | 旧端前缀和字段兼容 | 已交付 | WP-20 等效旧 TLS-only 被控关闭新前缀，再用配对码接入。Swift/Rust 可选字段和分帧测试。 |
| R-COMPAT-03 | 既有凭据、记录及手动节点 | 已交付 | WP-20 已有保存记录与配对码、WP-36/37 退出和同地址手动优先检查。 |
| R-COMPAT-04 | 端口、快捷键与失败取消 | 已交付 | `run-all-checks.sh` 及移动、Windows 默认互通保留基线行为，并覆盖拒绝、超时和取消。 |
| R-COMPAT-05 | 票据可选及接入码兼容 | 已交付 | WP-21/31 多种中继鉴权，WP-39 旧接入码兼容。 |
| R-NFR-01 | 停机时的既有和本地通信 | 已交付 | WP-20 AC-05 真实隔离停机验证控制流、已签发证书的 LAN 和手动接入。新跨账号申请需要服务。 |
| R-NFR-02 | 单机 HTTPS、SQLite 和 Compose | 已交付 | `check-server-docker.py` 验证 HTTPS、非 root、DERP 及独立管理接口，WP-42 两种 Linux 架构。 |
| R-NFR-03 | 服务端敏感配置加密 | 已交付 | [主密钥实现](../../server/internal/secret/secret.go)、各列附加认证数据及 `TestRewrapRollsBackAllFieldsAndCanBeRetried`。 |
| R-NFR-04 | 客户端本机加密状态和密钥 | 已交付 | WP-11 与 [07 § 1](07-clients.md#1-四端共同规则)规定 macOS 使用账户私有 KeyStore。其他端分别用 DPAPI、Keychain 和 AndroidKeyStore。同用户读取边界见 T2。 |
| R-NFR-05 | 原生应用共用 Go 内核 | 已交付 | [内核](../../account/kernel)及[原生连接](../../tailnet)，验证 Swift/Rust 双向交换、桌面子进程和移动 C ABI。 |

## 安全复查

| 编号 | 实现边界与检查证据 | 残余条件 |
| --- | --- | --- |
| T1 | `server/internal/accounts` 与 `server/internal/auth` 提供 Argon2id、身份限流、工作量证明、指数退避、TOTP 和改密撤销。参考 `TestLoginFailureResponseAndExponentialBackoff`、`TestForcedTwoFactorPolicyRestrictsWebAndNewDeviceLogin`、`TestNewDeviceMailRequiresVerificationConfigurationAndPreference`。 | 两步验证和新设备批准按管理员及用户设置。实际 SMTP 投递待验。 |
| T2 | `account/kernel/storage.go` 加密设备密钥及状态，请求需要设备签名。原生存储及恢复见 R-NFR-04，验证 WP-07、WP-11/14/16/17 和 `TestLogoutWithoutNetworkCleansOnlyAccountState`。 | macOS 使用账户私有文件保管独立的存储密钥。同一登录用户权限可能同时取得两份文件。iOS 换签后的身份隔离待真机查验。 |
| T3 | [请求签名](../../account/wire/request.go)有 120 秒时间校验。[去重账本](../../server/internal/auth/replay.go)只存带域区分的摘要和 300 秒期限，跨引导／已登记模式，重启继续拒绝。WP-43 `9712e07` 的 `TestNonceLedgerSharesModesAndExpiresAfterRestart`、`TestNonceLedgerAdmitsOneConcurrentReservationAcrossGuards`、`TestNonceLedgerReleasesRateDeniedAndFailedReservations`、清理精度及组间容量竞态检查。 | 时钟须准确。恢复历史备份时，其截止点之后的去重记录无法恢复。 |
| T4 | [账号客户端](../../account/kernel/client.go)检查系统信任或固定叶证书，以及正确的 serverID 和服务公钥。`TestPinOffersUnknownAuthorityOnlyAndRejectsRotation`、WP-20/31 四端证书固定及 WP-31 系统信任修复。 | 自签指纹从独立渠道核对。Windows 和 Android 的真实系统信任策略仍需现场抽查。 |
| T5 | 持久撤销时间、签名长轮询、已签发凭据清理及 Headscale 节点和入网密钥回收。`TestRemovalDeliversTerminalEventAndRejectsNextSignedRequest`、`TestAccountBanDeliversSignedOutAndDeletesPublicNodesBeforeExpiry`、WP-20 与 WP-41 原生检查。 | 离线被控端可能继续接受有效证书，直到其到期或收到撤销。公网的十秒目标待验。 |
| T6 | [QDAX1 内核](../../account/kernel/exchange.go)校验证书、签发方、目标与 H1 签名后才发证明。被控端复核会话、有效期和权限。`TestViewerWithholdsProofWhenHostHelloFails`、`TestHostFinishFencesSettingChangeDuringApproval`、Swift/Rust 帧互通。 | 账号服务参与签发信任。 |
| T7 | 验证码只在已认证的加密载荷校验。会话密钥由临时交换派生，固定密码本机使用加盐慢哈希。`TestExchangeFrameTamperingAndExpiry`、`TestIDVerificationModesAndStorage`。 | 口令强度与现场保密依赖用户及服务策略。 |
| T8 | `account/kernel/idconnect.go` 的签名来访、连续失败换码及 5 分钟起的递增锁定。服务端按账号、设备、来源和目标限流，验证失败计数只接受权威主机结果。`TestIDFailuresRotateAndEscalateLockThenResetOnSuccess`、`TestPhaseTwoAutoSuspensionFromKernelProofs`。 | 多个独立攻击来源仍消耗服务资源。默认和适用限额见 [04 § 10](04-server-api.md#10-限流默认值)。 |
| T9 | 随机九位 ID、等形通用失败及申请限额。`TestUnavailableTargetsReturnIdenticalBodies`、`TestSessionAttemptQuotasDoNotDependOnTargetExistence`。 | 调用者仍能观察到自己的成功会话与后续状态。 |
| T10 | 每账号对同一目标默认每小时 6 次，按已核实失败自动暂停，管理员可处置。见 `server/internal/sessions`、`server/internal/abuse/dashboard.go` 和 `TestConcurrentQuotaAndAuthenticatedFailureSuspension`。 | 公开运营仍需处理分散账号和向同一目标的集中请求。 |
| T11 | [公共网络策略](../../server/internal/lines/policy.go)整体生成与读回核对，默认按账号隔离。跨账号授权只限两节点与目标端口，结束和迁移后回收。`TestRealHeadscaleAccountConnectivity`、`TestRealHeadscaleSessionGrants`、`TestRealHeadscaleInstanceMigration`。 | 运营者负责管理 Headscale 和网络入口。拒绝覆盖未知外部策略。 |
| T12 | [应用内节点](../../tailnet/internal/accountnode/controller.go)仅发布实际共享端口，通过授权验证后创建转接。真实临时授权检查相邻非共享端口；WP-09/31 验证传输控制。 | 部署者独立配置的系统 VPN 或端口转发另属运维范围。 |
| T13 | 平台票据限制节点、角色、持票设备、目标与有效期。WP-39 验证限速、用量 HMAC、重放和 UTC 日配额。`TestSignedSessionsAndRelayTickets`、`TestRelayUsageSignatureReplayIdempotenceAndNextDayQuota` 及真实限速中继夹具。 | 配额按已收到的用量生效，存续电路继续。未确认用量存于进程内，异常退出可能丢失。计量信任已登记节点，Headscale 自身 DERP 不受此配额约束。 |
| T14 | [出站守卫](../../server/internal/outbound/client.go)逐地址核验、固定拨号、限制 HTTPS、禁代理和重定向、设置预算。逐项见下方 § 5 核对。 | 显式 IP/CIDR 例外由超级管理员掌控。官方 Tailscale 实际 OAuth 与密钥操作待验。 |
| T15 | [网页保护](../../server/internal/web/web.go)及 `session.go` 的 Secure、HttpOnly、SameSite=Lax Cookie、CSRF、CSP、角色与审计。`TestWebSetupRoleFencesAndSecurityHeaders`、`TestWebSessionListingScopedRevocationAndAudit`、WP-38/41 后台角色检查。 | 已持有权限的网页会话可按其角色操作。可查看并撤销旧会话。 |
| T16 | `server/internal/secret` 的 AES-GCM 及用途、所有权附加认证数据。口令及恢复码用哈希，短期令牌保存摘要。WP-42 `TestRewrapRollsBackAllFieldsAndCanBeRetried`、`TestDeleteAccountClearsCiphertextAndMigratingTopology`。 | 主密钥与数据库同时泄露会失去这一保护。历史快照按自身保留周期管理。 |
| T17 | [08 § 3](08-security.md#3-明确接受的风险) 明确服务是信任根。HTTPS、单机隔离、非 root 只读容器和管理员角色收缩访问。WP-42 验证在线备份、停机恢复、错钥和原子换钥。 | 服务或管理权限被接管仍能签发受信凭据或读取该部署获授权的秘密。 |
| T18 | [日志输出复查](#日志输出复查)覆盖进程输出、诊断、签名 HTTP、运维和子进程。18 项合成标记验证检查原值及编码变体。 | 外部代理、系统崩溃转储与邮件供应商日志由部署方核对。 |

### § 4 滥用防护核对

| 范围 | 验证 |
| --- | --- |
| 公开、邀请及登录 | `TestWebRegistrationInvitationVerificationAndPrivateRecovery`、`TestAbuseSettingsPOWPurposesAndBlockedEmailRegistration`、`TestLoginFailureResponseAndExponentialBackoff` 验证未验证邮箱、工作量证明、限流及相同错误。 |
| 注册、恢复和设备码的独立维度 | `TestRegistrationLimitsNormalizedUsernameAndMailboxWithoutCrossCharging`、`TestRecoveryLimitsSourceAndNormalizedMailboxIndependently`、`TestDeviceCodeLimitsVerifiedRequesterKeyAndActualApproverAccount`。 |
| 设备、线路和会话 | `TestSignedLineRoutesIssueKeyAndApplyEnrollmentLimit`、`TestAssignmentCapacityAndHealth`、`TestConcurrentQuotaAndAuthenticatedFailureSuspension`。设备限流、入网签发、公共容量、发起与并发逐项覆盖。 |
| 封禁、举报和名单 | `TestDeviceBanMatchesEitherSignedIdentityAndKeepsOrdinaryRevocation`、`TestAccountBanDeliversSignedOutAndDeletesPublicNodesBeforeExpiry`、`TestIPBlocksUseOrdinaryLimitResponseAndExpire`、`TestReportsRequireAnOwnedVisitAndShareDurableQuota`、`TestIDListModesRejectBeforeLockAndDoNotAffectSameAccount`。 |
| 票据限速和记账 | `TestRelayUsageSignatureReplayIdempotenceAndNextDayQuota`、WP-39 HMAC、超额 UDP 丢弃、受限 TCP 真实中继及旧接入码回归。 |

### § 5 出站请求核对

1. 个人 Headscale 只允许 HTTPS，端口为 443 或 1024–65535。拒绝地址中的身份凭据、查询和片段。`TestNormalizeHTTPSRejectsAmbiguousEndpoints`。
2. 先解析并核验全部地址，阻止未获准的回环、私网、链路本地、运营商网段、ULA、组播及特殊地址。只拨号到已校验 IP，仍按原域名做 TLS 验证。`TestBlockedAnswersPreventEveryDial`、`TestDialUsesOnlyTheValidatedAddressAndVerifiesOriginalName`。
3. 禁发重定向和系统代理环境请求。`TestAdminAllowlistAllowsLoopbackAndKeepsRedirectsAndProxiesOff` 核对 3xx 未转发，以及显式 IP 例外仅调整地址规则。
4. 连接含 DNS 预算 10 秒，读写套接字预算 10 秒，响应体最大 1 MiB。`TestConnectBudgetIncludesDNS`、`TestBodyBudgetBoundsStreamingAndStalledReads`。
5. 超级管理员维护默认空的精确 IP/CIDR 允许名单。真实个人 Headscale 夹具仅针对自身回环加例外。官方请求固定到 `api.tailscale.com`，`TestTailscaleUsesOAuthGrantForTaggedOneUseKeyAndRevocation` 及 `TestTailscalePreservesRevocationForPartialIssueAndSanitizesErrors` 覆盖 HTTPS 模拟接口。

### § 6 密钥和生命周期核对

| 数据 | 持有、比较与轮换 | 证据 |
| --- | --- | --- |
| 服务主密钥与密文 | 部署生成 32 字节，权限 0600，保管于数据库之外。AES-GCM 依用途绑定。停机 `keys rewrap` 一次事务写入，快照按对应密钥恢复。 | `TestMasterKeyAndAuthenticatedCiphertext`、`TestOnlineBackupAndOfflineRestoreProtectCurrentState`、`TestRewrapRollsBackAllFieldsAndCanBeRetried`。 |
| 证书与票据签名 | 初始化分别生成，主密钥加密私钥。立即切换新签名，旧公钥保留至相关有效期结束。部署者同步中继验签公钥。 | [服务签名钥匙](../../server/internal/keys/keys.go)、`TestWebPhaseTwoRelayRolesAndKeyRotation`。 |
| 设备密钥与本机存储密钥 | 内核生成 Ed25519 设备密钥藏于加密状态。原生生成并持有 32 字节存储密钥，平台差异见 R-NFR-04。身份冲突、退出和换签走不同恢复路径。 | [内核加密状态](../../account/kernel/storage.go)、WP-07/11/14/16/17。 |
| 远控凭据 | 可撤销的临时会话凭据留在内存。只有现场授予的长期信任才写本机安全存储，绑定账号、对端和本机。 | WP-10/13/15/26/29 的作用域、期限、回滚与撤销测试。 |
| 网络与用户配置 | 公共 Headscale API Key、个人线路和中继接入码按所属实例、账号或节点绑定密文。后台提供配置状态，所需入网数据从对应签名设备接口交付。 | WP-05/32/36、`TestDeleteAccountClearsCiphertextAndMigratingTopology`。 |
| 中继用量、邮件与两步验证 | 中继用量密钥由账号服务独立生成，节点保存在私有文件并用恒定时间核对 HMAC。SMTP 密码、TOTP 秘密、邮件验证码密文及举报说明纳入换钥。恢复码只作哈希存储与比较。 | `TestRelayUsageSignatureReplayIdempotenceAndNextDayQuota`、`TestWebMailConfigurationEncryptsPasswordAndEnablesPublicRegistration`、`TestTOTPAndRecoveryCodeAreSingleUse`、WP-42 换钥。 |

### 日志输出复查

逐组查阅项目拥有的日志、诊断写入、标准输出和标准错误调用点，并沿格式化参数追溯到结果或错误来源。协议管道、发送给用户的邮箱正文和有权限的显式密钥领取按数据交付核对。

| 输出位置 | 字段与验证边界 |
| --- | --- |
| 账号服务 HTTP、后台、指标 | [HTTP 包装器](../../server/internal/httpx/httpx.go)记录注册路由模板、状态、来源 IP、耗时。Panic 路径使用同一模板和固定错误。后台记录动作及其元数据，举报内容加密且不进审计。受保护指标使用路由、状态、节点 ID 和聚合值。 |
| 服务 CLI、邮件、出站与部署 | `quietdesk-server` 状态输出为版本、serverID、公钥或阶段结果，主密钥和 TLS 私钥从私有文件读取。通知正文只交给邮件传输，未配置邮件的日志只有用途。个人网络接口错误只带失败阶段及归类。`TestUnconfiguredMailLogsOnlyPurpose`、`TestTailscalePreservesRevocationForPartialIssueAndSanitizesErrors`。 |
| 中继与认证能力 | `relay/cmd/quietdesk-relay` 记录监听地址和启动失败，转发健康接口记录计数和能力。节点用量密钥只在后台获授权的首次领取返回。票据、用量 HMAC 和媒体数据由协议处理。Compose 部署提示操作者私下读取接入码文件。 |
| Go 内核、Tailnet 与 IPC | QDAX、登录密钥及入网响应走协议与内存桥或私有子进程管道。账号节点禁用 tsnet 的内部和用户日志。macOS 和 Windows 丢弃辅助进程 stderr。 |
| 链路与原生诊断 | [macOS DiagnosticLog](../../Sources/QuietDesk/DiagnosticLog.swift)只收枚举事件、数字和净化错误，由 `run-log-checks.sh` 验证。Windows 的账号错误使用桥接的受控消息，线格式解码失败仅给通用结果。Android 视频日志记录解码器状态，账号界面通过 JNI 回传结果。iOS 在移动桥处理账号状态。 |
| 构建、签名与测试 | 构建和发布输出元数据、公开更新密钥及签名验证结论。隔离夹具的诊断输出使用专用测试身份。正式系统日志与外部代理的实际配置另验。 |

在 `c568cb8` 运行 18 项 Go 服务定向测试。隔离测试里的日志检查额外比对合成标记的原值、JSON 转义、URL 路径与查询转义、Base64、Base64URL 和十六进制。覆盖密码、设备签名密钥与证书、入网和 Web 链接、设备码及新设备批准凭据、TOTP、恢复码及 SMTP 密码、Headscale API Key、票据、接入码、中继用量密钥、指标令牌、会话和举报说明。18 项均通过，测试摘要只写用例结果。扩展检查仅应用到测试夹具，运行使用独立合成账号。其中 `TestPasswordLoginKeepsDeviceIdentityAndEnforcesSignedIngress`、`TestWebOneTimeLinkAndEnrollmentQR`、`TestSignedLineRoutesIssueKeyAndApplyEnrollmentLimit`、`TestNewDeviceApprovalEnforcesOwnershipAndEnrollment`、`TestSignedSessionsAndRelayTickets`、`TestReportsRequireAnOwnedVisitAndShareDurableQuota` 和 `TestMetricsRejectsForwardedLoopbackAndUsesPatternLabels` 可从正常服务包定向复验。

账号服务请求日志包含来源 IP。邮件供应商、代理日志、操作系统崩溃转储和管理员导出的诊断各有独立访问边界。引用一次性链接时使用路由模板，从正式代理的请求日志移除实际路径和查询。[日志部署设置](../../server/README.md#https-和反向代理)

## 验收场景

| 编号 | 隔离验证和现场边界 |
| --- | --- |
| AC-01 | WP-20 回环登录链接到目录可用，iOS 1.012 秒、Android 0.026 秒。Android 隔离模拟器通过相册扫码。实体相机、系统浏览器及实际 30 秒全过程待验。 |
| AC-02 | WP-20/31 真实同账号 Swift 与 Rust 互通，有效局域网或 Headscale 线路直接进入会话。 |
| AC-03 | WP-20/37 的 Mac 文件和端口映射、Windows Wine 的文件哈希与获批目标回显、Android 模拟器的独立文件上传下载均通过。回环验证了作用域拒绝、文件路径隔离和撤销。实体被控首次批准交互待验。 |
| AC-04 | WP-20 在线撤销后 Mac 十秒内断开并拒绝旧凭据，iOS、Android 和 Windows Wine 均验证撤销。公网延迟另测。 |
| AC-05 | WP-20 实际隔离服务停机后已有传输、有效证书的 LAN 和手动配对正常。WP-31 的新跨账号请求在停机时给出服务不可用。 |
| AC-06 | WP-20 等效旧 TLS-only 被控与旧手动接入通过。用实际发布旧版在现场抽查提示与配对码。 |
| AC-07 | 固定真实 Headscale 两账号目录和组网视图隔离。在 WP-42 迁移到目标后重复验证。 |
| AC-08 | WP-31 实际 ID 授权及 `TestRealHeadscaleSessionGrants` 验证两节点单端口，结束后重复不可达。 |
| AC-09 | WP-31 和原生验收用真实 TLS 票据中继和 QDPT 合成画面。受控环境覆盖打洞与 UDP 阻断回退。异构公网与 NAT 待验。 |
| AC-10 | 内核模拟时钟验证五次失败、换码、锁定拒绝与到期解锁。WP-31/41 原生锁定回归。 |
| AC-11 | Mac 实际监听、Windows Wine 和 Android 被控能在无配对码时提供账号共享。实体 Android 的每次录屏确认待验。 |
| AC-12 | `TestOpenRegistrationRejectsUnverifiedAndLimitsSameIP` 验证未验邮箱及同源频率，WP-43 复核规范化身份限流。真实邮件送达待验。 |

## 现场待验

用专用测试账号和独立网络验证。记录待测版本、系统、架构、连接方向、实际线路和时间戳，截图前隐藏二维码、口令、令牌和真实地址。下列项目保持未验证。

| 场景 | 在现场核对 |
| --- | --- |
| Mac 实体设备 | 在 Apple 芯片和 Intel 支持机型核对 macOS 14 及当前系统的安装启动、稳定签名后的录屏和输入权限。同账号共享、首次映射批准、主控输入、会话确认与自动锁屏各做一次。 |
| Windows 实体设备 | 选相应 x64／ARM64 的安装包与便携包。核对混合 DPI、大型显示器、DPAPI 在原账户续用、防火墙、实际弹窗输入、远控结束和系统锁屏。 |
| iPhone／iPad | 使用真实相机扫一次性链接，计时进入目录并连接同账号设备。核对浏览器手递、Apple ID 重签或重装前后的应用钥匙串、前后台和本地网络许可。 |
| Android 实体设备 | 安装设备实际 ABI 的 APK，在 16 KiB 系统验动态库加载。在支持的机型分别测试相机扫码、每次启用共享的系统录屏确认、无障碍、前台服务恢复和系统证书信任。 |
| 真实官方 Tailscale | 在测试 tailnet 分别使用托管 OAuth 和共享预授权密钥，让两台设备新入网并完成远控，核对七天提醒、轮换和公共线路回退。[详细步骤](../tailscale.md#用真实官方-tailscale-账号确认) |
| 外部邮件与浏览器 | 实际 SMTP 账号发送注册、恢复、新设备邮件并核对收件与关闭偏好。用独立网页会话验证强制两步验证、逐个撤销、批准超时及来源 IP 的可信代理处理。 |
| 公开网络和运维 | 在异构 NAT 和公网检查真实 LAN／P2P／DERP／票据路径、UDP 受阻后的回退、限速时画面、十秒撤销和双实例迁移。隔离恢复演练核对账号签名身份与各数据卷。 |
| 发布环境 | 在获授权的远端 Actions、正式签名和发布流程复验。同一版本的本地构建、签名结构与校验和见构建记录。 |
