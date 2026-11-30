# WP-14 iOS：登录、我的设备与主控直连

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-14。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/07-clients.md` 的 § 1、§ 4、§ 8，`docs/account/06-kernel.md` 的 § 2、§ 4、§ 5，`docs/account/02-architecture.md` 的 § 6。
3. 阅读现有代码：`ios/QuietDeskMobile/MobileTailnetManager.swift`（C ABI 的调用方式）、`MobileViewerSession.swift`（`Target`、连接与已信任凭据流程）、`MobileConnectionViews.swift`（`MobileRootView`、设置与扫码入口）、`MobileCredentialStore.swift`、`MobileQRScannerView.swift`、`MobilePortMappingManager.swift`、`scripts/build-ios.sh`、`scripts/run-mobile-interop-checks.sh`。
4. 阅读 WP-09、WP-10 的交付记录，取得调用示例与公开接口。
5. 在 `docs/account/09-work-packages.md` 确认 WP-09、WP-10 已完成。未完成则停止并说明。

## 目标

iOS / iPadOS 应用可登录账号（首选扫码）、查看「我的设备」，并一键直连同账号设备。iOS 只作主控。

## 范围

- `MobileAccountManager.swift`：通过 `qd_account_start`、`qd_account_request`、`qd_account_stop` 使用进程内内核，实现 `AccountKernelBridge`；状态轮询；前后台切换调用 `account.setForeground`；存储密钥存入应用 Keychain（07 § 1）；状态目录按 07 § 1。能力标记为 `viewer`、`qdax1`。
- `MobileAccountViews.swift`：
  - 「设置 → 账号」：服务器地址与指纹确认；「扫码登录」（复用 `MobileQRScannerView`，识别 `quietdesk://enroll?` 后显示服务器地址并确认）；账号密码与两步验证；设备码登录；已登录后的账号信息、设备管理、为其他设备确认设备码、网页管理、退出登录。
  - 首页置顶「我的设备」分区，状态与文案按 07 § 8。
- 现有扫码与粘贴入口先识别登录链接，再交给邀请解析。
- `MobileViewerSession.swift`：`qd:` 目标走线路执行器与握手（复用 WP-10 的 `AccountExchange`），凭据以 `full` 作用域进入现有会话流程；重连复用凭据；会话结束关闭转接口并上报。
- `MobilePortMappingManager.swift`：`full` 作用域凭据可用于端口映射。
- 「连接详情」显示账号会话的实际线路。
- 构建：`ios/QuietDeskTailnet/QuietDeskTailnet.h` 的新声明已由 WP-09 提供，确认工程能链接。可选内置默认服务器地址，方式与 macOS 一致（Info.plist 键 `QuietDeskAccountServer`）。
- 扩展 `scripts/run-mobile-interop-checks.sh` 与 `AppChecks/MobileInteropChecks.swift`：真实内核动态库、真实账号服务、macOS 核心被控夹具，覆盖登录链接登录、同账号直连、端口映射、被移除后清除本机数据。

## 不在范围内

- 被控功能。
- 验证码模式与平台中继（WP-27）。
- 账号线路的管理界面（WP-34）。

## 验收

- `./scripts/build-ios.sh all` 成功，产物检查通过。
- `./scripts/run-mobile-interop-checks.sh` 通过，新增的账号场景全部通过，原有场景数量不减少。
- `swift build --product QuietDeskChecks` 与 `./scripts/run-account-exchange-checks.sh` 通过。
- 在 iOS 模拟器里对合成回环被控走查并截图：未登录、扫码确认、已登录、我的设备各状态、连接中、连接详情。说明真机相机扫码、钥匙串重签行为未验证。
- 未登录时首页与设置的现有内容不变。

## 交付

1. 分支 `account/wp-14-ios`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；模拟器截图路径与真机未验证项。
