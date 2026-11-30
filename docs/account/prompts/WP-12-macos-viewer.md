# WP-12 macOS：我的设备与主控直连

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-12。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/07-clients.md` 的 § 1、§ 3、§ 8，`docs/account/02-architecture.md` 的 § 6、§ 7、§ 8.2，`docs/account/03-wire-formats.md` 的 § 8 至 § 10。
3. 阅读 `docs/account/01-requirements.md` 的 R-DEV-04 至 R-DEV-06、§ 5。
4. 阅读现有代码：`Sources/QuietDesk/DeskModel.swift` 中的 `formTarget`、`prepareSessionLaunch`、`prepareQuickConnectLaunch`、`startLaunchedSession`、`Target` 与 `SessionLaunch`、内置组网转接的使用处（搜索 `services.tailnet.bridge`）、`fileTransferTarget` 与 `portMappingPairingKey`；`DeskModels.swift` 的会话管理；`ConnectionView.swift`；`ConnectionStore.swift`。
5. 在 `docs/account/09-work-packages.md` 确认 WP-11 已完成。未完成则停止并说明。

## 目标

macOS 主控端能从「我的设备」一键连接同账号设备：自动选路、完成握手、以 `full` 作用域进入现有会话，并可直接使用文件传输与端口映射。

## 范围

- 「全部设备」顶部的「我的设备」分区：数据来自账号快照；每行显示名称、平台、状态与原因（07 § 3「主控」、07 § 8）；只有 `connectable` 可点；未登录时不显示。本地记录的设备标识与账号设备一致时合并显示，原记录不改。
- `AccountRouteRunner.swift`：按 07 § 1「主控端：线路执行器」实现。`lan` 直连超时 1.5 秒；`line` 经 `account.line.open`；失败换线路的规则按 02 § 6。
- `DeskModel.swift`：
  - `formTarget` 与各 `prepare…Launch` 识别 `qd:` 目标。账号目标不需要配对码、端口和中继设置。
  - 会话启动：先执行线路执行器，得到凭据与线路后，用 `full` 作用域凭据走现有的受信任凭据通道；辅助通道沿用同一线路。
  - 自动重连：先复用内存凭据，被拒绝时重新握手。
  - 会话状态显示实际线路（局域网直连、公共网络及其 P2P 或 DERP 信息）。
  - 文件传输与端口映射：条件从"有手动配对码"改为"有手动配对码或 `full` 作用域凭据"。涉及 `fileTransferTarget`、`hasFileTransferPairing`、`portMappingPairingKey` 及其调用方。
  - 会话结束后关闭回环转接口并调用 `account.session.report`。
- 多会话：同一账号设备已有会话时切回该窗口，规则与现有记录一致。
- 流量统计与连接诊断沿用现有口径，账号会话的端点标签可读。
- 错误提示：无线路、对端不支持、握手被拒各有明确文案（07 § 8）。
- 手动输入 `qd:` 地址连接到本账号设备时与点击「我的设备」等效。连接其他账号的设备 ID 时提示"需要验证码，功能将在后续版本提供"。

## 不在范围内

- 被控端的任何改动（WP-13）。
- 验证码模式、平台中继线路（WP-26）。
- 重构 `DeskModel.swift` 中与账号无关的逻辑。

## 验收

- `swift build --product QuietDesk` 通过；`./scripts/run-all-checks.sh` 通过。
- `AppChecks` 新增检查并由 `scripts/run-account-app-checks.sh` 运行，用真实内核、真实账号服务和 Swift 核心被控端夹具覆盖：`lan` 线路连接成功；`lan` 不可达时回退到下一条；握手被拒不再换线路；`full` 凭据下文件通道与端口映射通道可用；重连复用凭据，凭据失效后重新握手；会话结束后转接口已关闭。
- 未登录时：「全部设备」界面与基线一致；`./scripts/run-connection-entry-checks.sh`、`./scripts/run-multi-session-checks.sh`、`./scripts/run-port-mapping-checks.sh`、`./scripts/run-file-transfer-checks.sh` 通过。
- 预览构建走查「我的设备」的五种状态并截图。

## 交付

1. 分支 `account/wp-12-macos-viewer`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；对 `DeskModel.swift` 的改动点列表，供 WP-13、WP-26 避免冲突。
