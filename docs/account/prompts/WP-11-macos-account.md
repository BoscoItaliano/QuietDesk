# WP-11 macOS：内核宿主与账号页面

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-11。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/07-clients.md` 的 § 1、§ 3、§ 8，`docs/account/06-kernel.md` 的 § 2、§ 4、§ 5.1、§ 5.2。
3. 阅读 `docs/account/01-requirements.md` 的 § 2、§ 3。
4. 阅读现有代码：`Sources/QuietDesk/EmbeddedTailnet.swift`（重点是 `TailnetNode` 的进程管理与 JSON 行收发）、`DeskModels.swift` 的 `DeskServices`、`DeskTheme.swift` 的 `DeskWorkspaceSection`、`KeyStore.swift`、`WorkspaceHubViews.swift`、`ConnectionQRCodeView.swift`、`AppDataLocation.swift`。
5. 阅读 WP-09 与 WP-10 的交付汇报或其在 `BUILD-AND-CHECKS.md` 的记录，取得调用示例。
6. 在 `docs/account/09-work-packages.md` 确认 WP-09、WP-10 已完成。未完成则停止并说明。

## 目标

macOS 应用能启动并管理账号内核，提供完整的账号页面：配置服务器、三种方式登录、查看与管理设备、添加设备、网页管理、退出登录。本工作包不改动连接与共享流程。

## 范围

- `AccountKernelProcess.swift`：启动 `Contents/Helpers/QuietDeskTailnet --account --state-dir <目录>`；JSON 行收发与按 `id` 匹配；请求超时；进程异常退出后最多每 5 秒重启一次并重发 `account.start`；应用退出时停止。实现 `AccountKernelBridge`。
- 存储密钥：按 07 § 1 生成并存入 `KeyStore` 的会话凭据文件。状态目录按 07 § 1。
- `AccountModel.swift`：持有快照，前台每 1 秒、后台每 5 秒按 `rev` 轮询；启动时机按 07 § 1；提供登录、取消、退出、设备改名与移除、生成登录链接、设备码查询与确认、网页链接、设置的方法。由 `DeskServices` 持有。
- `DeskWorkspaceSection` 增加 `account`，侧栏显示「账号」。
- `AccountView.swift`：按 07 § 3「账号页面」实现未登录与已登录两种状态，文案按 07 § 8。包括：服务器地址与指纹确认、三种登录入口、两步验证输入、设备码显示与倒计时、设备列表、添加设备（登录链接二维码用现有 `ConnectionQRCode` 生成）、通知列表、网页管理、退出登录确认。
- 构建时可内置默认服务器地址：`build-app.sh` 读取可选环境变量 `QUIETDESK_ACCOUNT_SERVER`，写入 Info.plist 的 `QuietDeskAccountServer`。未设置时为空，行为与基线一致。
- 内核不可用（辅助程序缺失、反复崩溃）时账号页面显示原因与重试，其他功能不受影响。
- `scripts/run-account-app-checks.sh` 与 `AppChecks/AccountKernelChecks.swift`：在临时目录启动真实账号服务与真实内核进程，覆盖登录、目录、改名、移除、退出登录、进程崩溃后恢复。

## 不在范围内

- 「我的设备」的连接、`qd:` 目标、线路执行（WP-12）。
- 被控端握手、共享相关改动（WP-13）。
- 账号线路卡片的开关与网页登录（WP-34）。本工作包只在账号页面只读显示公共网络状态一行。

## 验收

- `swift build --product QuietDesk` 通过；`./scripts/run-app-checks.sh` 与 `./scripts/run-account-app-checks.sh` 通过。
- 未配置服务器且未登录时，应用不启动账号内核进程（检查里断言没有子进程），现有检查 `./scripts/run-all-checks.sh` 通过。
- 用独立 bundle ID 的预览构建走查账号页面的各状态：未配置服务器、指纹确认、三种登录、两步验证、登录失败、已登录、添加设备、内核不可用。账号数据用标注为合成的假内核桥。截图放 `outputs/`，在记录里列出路径。
- `./build-app.sh universal` 成功，`xcrun lipo -archs` 显示应用与辅助程序均含 arm64 与 x86_64，`codesign --verify --deep --strict` 通过。
- 存储密钥不出现在日志与 UserDefaults 里。

## 交付

1. 分支 `account/wp-11-macos-account`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；界面截图路径；未做真机多设备验证的说明。
