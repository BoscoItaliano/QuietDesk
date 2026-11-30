# WP-34 macOS 与 iOS：账号线路界面

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-34。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/07-clients.md` 的 § 1、§ 3、§ 4、§ 8，`docs/account/06-kernel.md` 的 § 4、§ 5.3、§ 10，`docs/account/02-architecture.md` 的 § 5。
3. 阅读现有代码：`Sources/QuietDesk/WorkspaceHubViews.swift` 的 `NetworkWorkspaceView`、`TailnetSettingsView.swift`、`EmbeddedTailnet.swift` 的 `loginURL`；`ios/QuietDeskMobile/MobileTailnetSettingsSheet.swift`、`MobileAccountViews.swift`。
4. 阅读 WP-33 的调用示例。
5. 在 `docs/account/09-work-packages.md` 确认 WP-12、WP-14、WP-33 已完成。未完成则停止并说明。

## 目标

macOS 与 iOS 显示并管理账号线路：每条线路的真实状态、本机开关、网页登录入口、到期提醒，以及会话里的线路名称。

## 范围

**macOS**

- 「网络与线路」增加「账号线路」分区。每条线路一张卡片：名称、类型、状态与内核给出的说明、组网地址（可复制）、对端数、本机开关（`account.line.setEnabled`）。未登录时不显示分区。
- `interactive` 线路处于等待登录时显示「网页登录」，调用 `account.line.login` 后用系统浏览器打开快照里的 `authURL`。只打开内核给出的地址。
- 公共网络不可用时显示原因：容量已满、账号无权使用、实例异常。
- 本机手动节点与某条账号线路指向同一网络时显示提示：两者独立运行，可停用手动节点。不自动处理。
- 「管理个人线路」按钮用 `account.webLink` 打开个人中心。
- `lineExpiring` 通知显示在账号页面与对应卡片上。
- 会话状态与连接诊断里，账号线路显示为线路名称加 P2P 或 DERP 信息。

**iOS**

- 「设置」增加「账号线路」：同样的卡片信息、开关与网页登录（用系统浏览器或应用内浏览器打开 `authURL`）。
- 「连接详情」显示线路名称。
- 回到前台时线路状态立即刷新。

## 不在范围内

- 新增、编辑、删除个人线路（在网页完成）。
- 手动节点设置界面的改动，除上述提示外。
- Windows 与 Android（WP-35）。

## 验收

- `swift build --product QuietDesk` 通过；`./scripts/run-all-checks.sh` 通过；`./scripts/build-ios.sh all` 成功。
- `scripts/run-account-app-checks.sh` 新增检查：线路开关调用内核并反映到快照；`interactive` 线路的登录入口只在等待登录时出现；未登录时没有账号线路分区。
- `./scripts/run-mobile-interop-checks.sh` 通过。
- 预览构建与 iOS 模拟器走查并截图：运行中、等待网页登录、等待管理员批准、容量已满、已停用、到期提醒、与手动节点同网的提示。账号数据用标注为合成的假内核桥。
- 未登录时「网络与线路」与 iOS「设置」的现有内容不变；`./scripts/run-connection-entry-checks.sh` 通过。

## 交付

1. 分支 `account/wp-34-apple-lines-ui`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；截图路径；未在真实 Headscale 与官方 Tailscale 上走查的说明。
