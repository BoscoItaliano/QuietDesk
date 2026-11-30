# WP-35 Windows 与 Android：账号线路界面

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-35。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/07-clients.md` 的 § 1、§ 6、§ 7、§ 8，`docs/account/06-kernel.md` 的 § 4、§ 5.3、§ 10，`docs/account/02-architecture.md` 的 § 5。
3. 阅读现有代码：`windows/app/src/win/workspace.rs` 与 `ui.rs` 的网络页面、`tailnet.rs` 的登录地址校验与浏览器打开方式；`android/app/src/main/java/local/quietdesk/mobile/NetworkTunnelDialogs.java`、`account/AccountActivity.java`。
4. 阅读 WP-33 的调用示例。
5. 在 `docs/account/09-work-packages.md` 确认 WP-16、WP-17、WP-33 已完成。未完成则停止并说明。

## 目标

Windows 与 Android 显示并管理账号线路：每条线路的真实状态、本机开关、网页登录入口、到期提醒，以及会话里的线路名称。

## 范围

**Windows**

- 「网络与线路」增加「账号线路」分区。每条线路显示名称、类型、状态与内核给出的说明、组网地址（可复制）、对端数、本机开关（`account.line.setEnabled`）。未登录时不显示。
- `interactive` 线路等待登录时显示「网页登录」，调用 `account.line.login` 后用系统浏览器打开快照里的 `authURL`。只打开内核给出的地址。
- 公共网络不可用的原因、与手动节点同网的提示、「管理个人线路」（`account.webLink`）、到期提醒。
- 会话底栏显示线路名称加 P2P 或 DERP 信息。
- `wincheck.rs` 增加相应检查。

**Android**

- 「设置」增加「账号线路」：同样的信息、开关与网页登录（用系统浏览器打开）。
- 「连接详情」显示线路名称。
- 回到前台时线路状态立即刷新；被控共享的前台服务运行期间线路保持运行。

## 不在范围内

- 新增、编辑、删除个人线路（在网页完成）。
- 手动节点设置界面的改动，除上述提示外。
- macOS 与 iOS（WP-34）。

## 验收

- `(cd windows && cargo fmt --check)`；主机目标、两个 Windows 目标与 `aarch64-linux-android` 的 Clippy 通过；`(cd windows && cargo test --locked -p quietdesk-core)` 通过。
- `./scripts/build-windows.sh all` 与 `./scripts/build-android.sh all` 成功。
- `./scripts/run-windows-interop-checks.sh` 与 `./scripts/run-mobile-interop-checks.sh` 通过。
- `./scripts/run-windows-wine-checks.sh` 通过（需要 Docker，不可用时列为未验证项）。
- Android 模拟器走查并截图：运行中、等待网页登录、容量已满、已停用、到期提醒。
- 未登录时两端的网络设置界面与基线一致。
- 说明未在物理 Windows 上验证的界面项。

## 交付

1. 分支 `account/wp-35-rust-lines-ui`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；截图路径；物理设备待验清单。
