# WP-29 Windows：平台中继接入与 ID 连接

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-29。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/01-requirements.md` 的 § 6，`docs/account/06-kernel.md` 的 § 9，`docs/account/07-clients.md` 的 § 1、§ 6、§ 8，`docs/account/02-architecture.md` 的 § 6、§ 8.3。
3. 阅读 `docs/windows-plan.md` 的 WP10 条目与 `docs/relay-protocol.md`。
4. 阅读 WP-17 的交付记录，以及 WP-23、WP-25 的调用示例。
5. 阅读现有代码：`windows/core/src/relay.rs` 的主控桥与被控登记、`windows/core/src/host.rs` 的 `run_with_relay_assist`、`android/rust-jni/src/host_bridge.rs` 与 `lib.rs` 里它们的用法（作为接线参照）、`windows/app/src/win/app.rs`、`approved_connections.rs`、`workspace.rs`、`ui.rs`。
6. 在 `docs/account/09-work-packages.md` 确认 WP-17、WP-23、WP-25 已完成。未完成则停止并说明。

## 目标

Windows 应用接入平台中继（仅由账号内核下发票据的节点），并支持 ID 连接的两端。

## 范围

**平台中继接线**

- 主控：线路执行器支持 `relay` 线路，用 `RelayViewerBridge`（票据提供者取自 `relay.viewerTicket`，指纹固定），会话连接拨向桥的本机端口。媒体的 UDP 租约与打洞沿用核心的现有实现。
- 被控：`features.platformRelay` 为真且共享中时，用 `relay.hostTicket` 的票据提供者启动 `RelayHostRegistration`，入站电路转接到本机共享监听；宿主会话使用 `run_with_relay_assist`。用 `relay.hostStatus` 上报登记状态。
- 会话底栏显示中继线路及可取得的直连或中转状态。
- 不新增手动中继设置界面。

**ID 连接**

- 被控：「本机共享」的设备 ID 与验证码卡片（复制、隐藏、刷新、锁定时间、不可用原因）与设置项（R-ID-03）。验证码模式握手作用域 `desktop`；`approve` 直接放行；`confirm` 弹出确认，提供「同意」「同意并信任」「拒绝」。「同意并信任」用现有 `approved_connections.rs` 签发长期凭据，出现在「已授权设备」里。握手通过后 `session.begin`，结束或失败时 `session.end`；按设置在会话结束后锁屏。
- 主控：「全部设备」增加「通过设备 ID 连接」。流程、`desktop` 作用域限制、结果提示、`qd:` 记录与长期凭据的保存按 07 § 1、§ 8。未登录时入口置灰并说明原因。

- `wincheck.rs` 增加相应的 Win32 检查。

## 不在范围内

- 用户手动配置的自托管中继（`docs/windows-plan.md` WP10 的其余部分）。
- 黑白名单与举报。

## 验收

- `(cd windows && cargo fmt --check)`；主机目标与两个 Windows 目标的 Clippy 通过；`(cd windows && cargo test --locked -p quietdesk-core)` 通过。
- `./scripts/build-windows.sh all` 成功。
- `./scripts/run-windows-interop-checks.sh` 通过，新增：Rust 被控（经平台中继登记）与 Swift 主控的 ID 连接；Swift 被控与 Rust 主控的 ID 连接；验证码错误与锁定；`confirm` 与「同意并信任」后的长期凭据重连；同账号经中继线路。原有项数不减少。
- `./scripts/run-windows-wine-checks.sh` 通过（需要 Docker，不可用时列为未验证项）。
- 未登录时界面与行为不变。界面与日志里不出现固定密码明文。
- 更新 `docs/windows-plan.md` 的 WP10 条目，如实说明已接入的范围。

## 交付

1. 分支 `account/wp-29-windows-idconnect`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；逐条回答 `docs/account/08-security.md` § 8；物理 Windows 待验清单。
