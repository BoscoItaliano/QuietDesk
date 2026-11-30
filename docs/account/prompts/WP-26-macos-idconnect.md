# WP-26 macOS：设备 ID 与验证码

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-26。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/01-requirements.md` 的 § 6，`docs/account/06-kernel.md` 的 § 9，`docs/account/07-clients.md` 的 § 1、§ 3、§ 8，`docs/account/02-architecture.md` 的 § 6、§ 7、§ 8.3。
3. 阅读 `docs/account/03-wire-formats.md` 的 § 9.4、§ 9.5、§ 10。
4. 阅读 WP-12、WP-13 记录的 `DeskModel.swift` 改动点，以及 WP-23、WP-24 的调用示例。
5. 阅读现有代码：`Sources/QuietDesk/SharingView.swift`、`ConnectionApprovalPanel.swift`、`ConnectionEntryView.swift`、`KeyStore.swift` 的 `ApprovedConnectionStore`、`SystemScreenLock.swift`、`DeskModel.swift` 里中继登记与主控桥的使用处（搜索 `RelayHostRegistration(` 与 `RelayViewerBridge(`）。
6. 在 `docs/account/09-work-packages.md` 确认 WP-12、WP-13、WP-23、WP-24 已完成。未完成则停止并说明。

## 目标

macOS 支持 ID 连接的两端：被控端显示设备 ID 与验证码并可设置，接受验证码握手；主控端凭设备 ID 与验证码连接其他账号的设备。同时接入平台中继线路。

## 范围

**被控**

- 「本机共享」页的设备 ID 与验证码卡片：设备 ID 可复制；验证码可隐藏、复制、手动刷新；锁定时显示解除时间；`idConnect.available` 为假时显示内核给出的原因。未登录时不显示卡片。
- 设置项（R-ID-03）：谁可以连接本机、验证方式、验证码形态、更新策略、固定密码（设置与清除，输入框不回显已保存的密码）、非同账号会话结束后自动锁屏。全部绑定内核的 `idConnect`。
- 握手：验证码模式的 `decision` 作用域为 `desktop`。`approve` 直接放行；`confirm` 弹出确认面板（07 § 8 文案），提供「同意」「同意并信任」「拒绝」，60 秒无操作视为拒绝。
- 「同意并信任」：用现有 `ApprovedConnectionStore` 签发长期凭据（作用域 `desktop`），凭据以 `persistent` 为真、`exp` 为 0 完成握手。它出现在现有「已信任设备」列表里并可撤销。
- 握手通过后调用 `session.begin`（角色为被控），会话结束或握手失败时调用 `session.end`。会话结束后按设置调用现有的锁屏。
- 平台中继登记：`features.platformRelay` 为真且共享中时，用 `relay.hostTicket` 的票据提供者启动一个独立的 `RelayHostRegistration`，并用 `relay.hostStatus` 上报登记状态。它与用户手动配置的中继节点互不影响，不出现在手动节点列表里。

**主控**

- 「全部设备」增加「通过设备 ID 连接」：输入设备 ID（接受空格与连字符）与验证码。未登录时入口置灰并说明原因（R-ID-01）。
- 流程：`account.routes {"nid"}`；目标属于本账号时按同账号流程；否则按线路计划依次尝试 `line` 与 `relay`，在线路上执行验证码模式握手；通过后调用 `session.begin`，结束时调用 `session.end`。
- 线路执行器支持 `relay` 线路：用 `RelayViewerBridge` 与 `relay.viewerTicket` 的票据提供者，按下发的指纹固定证书。同账号的线路计划出现 `relay` 时同样可用。
- `desktop` 作用域的会话不提供端口映射与独立文件传输入口。
- 结果提示（07 § 8、03 § 9.5）：验证码不正确、对方已锁定及可重试时间、对方拒绝、对方不可连接、无可用线路、配额已用尽。
- 记录：连接成功后可保存为 `qd:` 记录，不保存验证码。对方选择了「同意并信任」时，把长期凭据保存到本机凭据文件并与记录关联；下次连接先申请会话取得线路，再直接用长期凭据连接，被拒绝时回到输入验证码。

## 不在范围内

- 黑白名单与举报（WP-41、WP-38）。
- 用户手动中继设置的任何改动。
- 其他平台。

## 验收

- `swift build --product QuietDesk` 通过；`./scripts/run-all-checks.sh` 通过。
- `scripts/run-account-app-checks.sh` 新增检查，用真实内核、真实账号服务与 WP-21 的真实中继覆盖：两个账号经中继线路完成 ID 连接（AC-09）；验证码错误的提示；连续 5 次错误后锁定且正确验证码被拒（AC-10）；`confirm` 的同意、拒绝、超时；「同意并信任」后凭长期凭据再次连接且无需验证码，撤销后回到需要验证码；`afterSession` 更新；同账号目标按设备 ID 连接走同账号流程；`desktop` 会话的文件与端口映射通道被拒。
- 平台中继登记不影响手动中继：`./scripts/run-relay-connection-checks.sh` 与 `./scripts/run-relay-client-checks.sh` 的现有模式通过。
- 未登录时「本机共享」与「全部设备」与基线一致。
- 预览构建走查并截图：验证码卡片各状态（正常、隐藏、锁定、不可用）、设置项、确认面板、ID 连接入口与各类结果提示。
- 界面与日志里不出现固定密码明文。

## 交付

1. 分支 `account/wp-26-macos-idconnect`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；逐条回答 `docs/account/08-security.md` § 8；截图路径。
