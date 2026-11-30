# WP-28 Android：ID 连接（主控与被控）

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-28。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/01-requirements.md` 的 § 6，`docs/account/06-kernel.md` 的 § 9，`docs/account/07-clients.md` 的 § 1、§ 7、§ 8，`docs/account/02-architecture.md` 的 § 6、§ 8.3。
3. 阅读 WP-16、WP-18 的交付记录，以及 WP-23、WP-25 的调用示例。
4. 阅读现有代码：`android/rust-jni/src/lib.rs`（主控的线路执行与中继桥）、`host_bridge.rs`（被控握手、会话凭据表、现有的中继登记）、`HostSharingActivity.java`、`HostCaptureService.java`、`MainActivity.java`、`session/SessionActivity.java`。
5. 在 `docs/account/09-work-packages.md` 确认 WP-18、WP-23、WP-25 已完成。未完成则停止并说明。

## 目标

Android 支持 ID 连接的两端，并接入平台中继线路。

## 范围

**主控**

- 「连接」页增加「通过设备 ID 连接」：设备 ID 与验证码。未登录时置灰并说明原因。
- Rust 主控流程支持验证码模式与 `relay` 线路：`RelayViewerBridge` 使用票据提供者（取自 `relay.viewerTicket`）与指纹固定。握手通过后 `session.begin`，结束时 `session.end`。
- `desktop` 作用域的会话不提供端口映射入口。
- 结果提示按 07 § 8 与 03 § 9.5。等待对方确认时可取消。
- 记录：可保存为 `qd:` 记录，不保存验证码。凭据为 `persistent` 时用现有的审批凭据存储按记录保存，下次先申请会话再直接使用。

**被控**

- 共享页的设备 ID 与验证码卡片：复制、隐藏、手动刷新、锁定时间、不可用原因。
- 设置项（R-ID-03）绑定内核的 `idConnect`。「非同账号会话结束后自动锁屏」仅在无障碍服务可执行锁屏时显示。
- 握手：验证码模式作用域 `desktop`。`approve` 直接放行；`confirm` 弹出对话框，只有「同意」与「拒绝」。Android 被控端没有持久的已信任设备存储，本阶段不提供「同意并信任」，在状态表备注里登记为遗留。
- 握手通过后 `session.begin`（被控），会话结束或握手失败时 `session.end`。
- 平台中继登记：`features.platformRelay` 为真且共享中时，用 `relay.hostTicket` 的票据提供者登记，并用 `relay.hostStatus` 上报。与用户手动配置的中继节点互不影响。

## 不在范围内

- 黑白名单与举报。
- Android 被控端的 8 位数字审批与已信任设备存储。

## 验收

- `(cd windows && cargo fmt --check)`；对 `aarch64-linux-android` 的 Clippy 通过；`(cd windows && cargo test --locked -p quietdesk-core)` 通过。
- `./scripts/build-android.sh all` 成功。
- `./scripts/run-mobile-interop-checks.sh` 通过，新增：Android 主控经中继线路对 macOS 核心被控完成 ID 连接；Android 被控对 Swift 主控完成 ID 连接；验证码错误与锁定；`confirm` 的同意与拒绝；`afterSession` 更新。原有场景数量不减少。
- Android 模拟器走查并截图：验证码卡片与设置、确认对话框、ID 连接入口与结果提示。
- 未登录时各页面与基线一致。界面与日志里不出现固定密码明文。

## 交付

1. 分支 `account/wp-28-android-idconnect`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；逐条回答 `docs/account/08-security.md` § 8；遗留事项。
