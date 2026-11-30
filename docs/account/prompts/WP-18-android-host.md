# WP-18 Android：被控接入

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-18。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/07-clients.md` 的 § 1、§ 7、§ 8，`docs/account/03-wire-formats.md` 的 § 9.1、§ 9.4、§ 10、§ 11，`docs/account/02-architecture.md` 的 § 7、§ 8。
3. 阅读 `docs/account/01-requirements.md` 的 § 5。
4. 阅读现有代码：`android/rust-jni/src/host_bridge.rs`（入站连接的处理、配对码校验、中继登记）、`android/app/src/main/java/local/quietdesk/mobile/host/HostSharingActivity.java`、`HostCaptureService.java`，以及 `windows/app/src/win/app.rs` 里 WP-17 完成的被控实现（若已完成，可作参照）。
5. 在 `docs/account/09-work-packages.md` 确认 WP-16 已完成。未完成则停止并说明。

## 目标

Android 被控端接受同账号设备的握手并签发会话凭据，已登录时无需配对码即可共享，设备被移出账号后立即断开。

## 范围

- `rust-jni/src/host_bridge.rs`：
  - 入站连接按 `classify` 分流，处理 `Incoming::Exchange` 与 `Incoming::Trusted`。Android 被控目前只走手动配对码路由，本工作包为它补上会话凭据的受信任路由。
  - 内存会话凭据表：登记、查找、按设备清理、到期清理。每条已认证连接关联凭据 ID。
  - 握手由 Rust 直接调用内核完成。`approve` 直接放行；`confirm` 通过宿主事件通知 Java 弹出确认，60 秒无操作视为拒绝。
  - 清理并断开的时机按 07 § 1。
- 无手动配对码的共享（R-SAME-04）：已登录时可不设置配对码开始共享。未登录时行为与基线一致。
- `HostCaptureService.java`：共享开始、结束、端口或地址变化时调用 `account.host.set`；前台服务运行期间内核保持前台状态。
- `HostSharingActivity.java`：「允许本账号设备直接连接」「每次连接仍需本机确认」；无配对码时的说明（07 § 8）；确认对话框。
- 登录后的能力标记改为 `host`、`viewer`、`qdax1`。Android 被控不提供端口映射与文件通道。
- 被控端的系统权限流程不变：每次共享仍需现场确认屏幕采集，远端控制仍需无障碍服务已连接。

## 不在范围内

- 验证码模式与平台中继票据（WP-28）。
- 8 位数字审批在 Android 被控端的支持。

## 验收

- `(cd windows && cargo fmt --check)`；`source scripts/android-toolchain.sh` 后对 `aarch64-linux-android` 的 Clippy 通过。
- `./scripts/build-android.sh all` 成功。
- `./scripts/run-mobile-interop-checks.sh` 通过，新增：Android 被控（Rust JNI 宿主夹具）与 Swift 主控经真实内核完成同账号握手并推流；开启现场确认后的同意与拒绝；关闭直连开关后握手被拒；移除主控设备后连接被断开；无配对码共享可用且手动路由不可用。原有场景数量不减少。
- 未登录时共享页与基线一致。
- 在 Android 模拟器里走查共享页的新开关与确认对话框并截图。说明真实录屏授权与厂商差异未验证。

## 交付

1. 分支 `account/wp-18-android-host`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；逐条回答 `docs/account/08-security.md` § 8。
