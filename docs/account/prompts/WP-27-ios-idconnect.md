# WP-27 iOS：ID 连接

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-27。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/01-requirements.md` 的 § 6，`docs/account/06-kernel.md` 的 § 9，`docs/account/07-clients.md` 的 § 1、§ 4、§ 8，`docs/account/02-architecture.md` 的 § 6。
3. 阅读 WP-14 的交付记录，以及 WP-23、WP-24 的调用示例。
4. 阅读现有代码：`ios/QuietDeskMobile/MobileViewerSession.swift`（账号目标、中继桥、已信任凭据的保存）、`MobileConnectionViews.swift`、`MobileCredentialStore.swift`、`MobileRelayStore.swift`。
5. 在 `docs/account/09-work-packages.md` 确认 WP-14、WP-23、WP-24 已完成。未完成则停止并说明。

## 目标

iOS / iPadOS 主控端可凭设备 ID 与验证码连接其他账号的设备，并支持平台中继线路。

## 范围

- 首页增加「通过设备 ID 连接」：输入设备 ID（接受空格与连字符，数字键盘）与验证码。未登录时入口置灰并说明原因。
- 流程：`account.routes {"nid"}`；目标属于本账号时按同账号流程；否则按线路计划依次尝试 `line` 与 `relay`，执行验证码模式握手；通过后 `session.begin`，结束时 `session.end`。
- 线路执行器支持 `relay` 线路：`RelayViewerBridge` 加 `relay.viewerTicket` 的票据提供者，按下发的指纹固定证书。同账号线路计划里的 `relay` 同样可用。
- `desktop` 作用域的会话不提供端口映射入口。
- 结果提示按 07 § 8 与 03 § 9.5。等待对方现场确认时显示等待状态并可取消。
- 记录：连接成功后可保存为 `qd:` 记录，不保存验证码。握手结果的凭据为 `persistent` 时，用现有的已信任凭据存储按记录保存；下次先申请会话取得线路，再直接用长期凭据连接，被拒绝时回到输入验证码。
- 「连接详情」显示账号服务牵线的线路类型。
- 扩展 `scripts/run-mobile-interop-checks.sh`：真实内核、真实账号服务、WP-21 的真实中继、macOS 核心被控夹具，覆盖 ID 连接成功、验证码错误、对方锁定、长期凭据重连。

## 不在范围内

- 被控功能、黑白名单、举报。
- 手动中继设置的改动。

## 验收

- `./scripts/build-ios.sh all` 成功。
- `./scripts/run-mobile-interop-checks.sh` 通过，新增场景全部通过，原有场景数量不减少。
- `./scripts/run-account-exchange-checks.sh` 通过。
- iOS 模拟器走查并截图：ID 连接入口、等待确认、各类结果提示、保存的 `qd:` 记录。
- 未登录时首页的现有内容不变。

## 交付

1. 分支 `account/wp-27-ios-idconnect`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；模拟器截图路径与真机未验证项。
