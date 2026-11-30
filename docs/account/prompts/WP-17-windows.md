# WP-17 Windows：内核宿主、登录、主控与被控

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-17。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/07-clients.md` 的 § 1、§ 6、§ 8，`docs/account/06-kernel.md` 的 § 2、§ 4、§ 5，`docs/account/02-architecture.md` 的 § 6 至 § 8，`docs/account/03-wire-formats.md` 的 § 9.1、§ 10、§ 11。
3. 阅读 `docs/account/01-requirements.md` 的 § 2、§ 3、§ 5。
4. 阅读现有代码：`windows/app/src/win/tailnet.rs`（辅助程序的释放、启动与请求）、`app.rs`（`open_host_connection`、`settle_approval`、主控连接流程）、`approved_connections.rs`、`settings.rs`、`workspace.rs`、`ui.rs`、`windows/app/build.rs`、`windows/app/src/bin/wincheck.rs`，以及 `scripts/build-windows.sh`、`scripts/run-windows-interop-checks.sh`、`scripts/run-windows-wine-checks.sh`。
5. 阅读 WP-09、WP-15 的交付记录，取得调用示例与公开接口。
6. 在 `docs/account/09-work-packages.md` 确认 WP-09、WP-15 已完成。未完成则停止并说明。

## 目标

Windows 应用具备阶段一的全部账号能力：内核宿主、账号页面、「我的设备」与主控直连、被控端握手与无配对码共享。

## 范围

- `src/win/tailnet.rs`：把辅助程序的释放与启动抽成可带参数的公共函数。手动节点的行为不变。
- `src/win/account.rs`：内核宿主。以 `--account --state-dir %LOCALAPPDATA%\QuietDesk\Account` 启动辅助程序；JSON 行收发按 `id` 匹配，支持并发请求；状态轮询线程；异常退出后最多每 5 秒重启；应用退出时停止。实现 `AccountBridge`。启动时机按 07 § 1。
- `src/win/settings.rs`：存储密钥字段（DPAPI，做法与现有配对码相同）；`qd:` 记录。
- `src/win/account_ui.rs` 与 `workspace.rs`、`ui.rs`：侧栏「账号」页面（服务器与指纹确认、账号密码与两步验证、粘贴登录链接、设备码登录、已登录的账号信息与设备管理、添加设备的登录链接二维码与设备码确认、网页管理、退出登录）；「全部设备」顶部的「我的设备」；「本机共享」的「允许本账号设备直接连接」「每次连接仍需本机确认」。二维码用现有的本地生成实现。文案按 07 § 8。
- 主控（`app.rs`）：线路执行器（`lan`、`line`）、握手、以会话凭据走现有的受信任连接，辅助通道沿用同一线路；重连先复用凭据；会话底栏显示实际线路；会话结束关闭转接口并上报。
- 被控（`app.rs`）：`open_host_connection` 处理 `Incoming::Exchange`；内存会话凭据表与 `approved_connections.rs` 并列，查找时先查会话凭据表；`approve` 直接放行，`confirm` 弹出确认；凭据清理与断开的时机按 07 § 1；共享状态变化时调用 `account.host.set`。
- 无手动配对码的共享（R-SAME-04），规则与 07 § 3「被控」相同。未登录时行为与基线一致。
- Windows 被控端不提供端口映射与文件通道，能力标记为 `host`、`viewer`、`qdax1`。
- 可选内置默认服务器地址：`build.rs` 读取可选环境变量 `QUIETDESK_ACCOUNT_SERVER`。
- `wincheck.rs`：账号相关的 Win32 检查（内核宿主的启动与重启、设置读写、凭据表）。

## 不在范围内

- 平台中继接入与验证码模式（WP-29）。
- 账号线路的管理界面（WP-35）。
- Windows 被控端的端口映射、文件传输服务。

## 验收

- `(cd windows && cargo fmt --check)`；先 `source scripts/windows-toolchain.sh`，再对主机目标与 `x86_64-pc-windows-gnullvm`、`aarch64-pc-windows-gnullvm` 运行 `cargo clippy --locked --all-targets -- -D warnings` 均通过。
- `(cd windows && cargo test --locked -p quietdesk-core)` 通过。
- `./scripts/build-windows.sh all` 成功，PE 与 DLL 导入检查通过。
- `./scripts/run-windows-interop-checks.sh` 通过，新增：Rust 被控与 Swift 主控、Swift 被控与 Rust 主控经真实内核完成同账号握手并建立会话；移除设备后被控端断开；无配对码共享。
- `./scripts/run-windows-wine-checks.sh`（需要 Docker）通过，新增的 `wincheck` 项通过。环境不可用时列为未验证项。
- 未登录时工作台界面与行为不变，`settings.json` 不出现新字段以外的变化。
- 说明未在物理 Windows 上验证的项目：界面布局与 DPI、DPAPI 存储密钥跨版本读取、辅助程序的释放与防火墙提示。

## 交付

1. 分支 `account/wp-17-windows`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；逐条回答 `docs/account/08-security.md` § 8；物理 Windows 待验清单。
