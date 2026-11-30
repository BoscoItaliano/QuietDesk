# WP-16 Android：登录、我的设备与主控直连

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-16。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/07-clients.md` 的 § 1、§ 7、§ 8，`docs/account/06-kernel.md` 的 § 2、§ 4、§ 5，`docs/account/02-architecture.md` 的 § 6。
3. 阅读现有代码：`android/rust-jni/src/tailnet_bridge.rs`（`dlsym` 的做法）、`lib.rs`（主控启动配置 `StartViewerConfig`、已信任凭据流程、端口映射命令）；`android/app/src/main/java/local/quietdesk/mobile/` 下的 `core/NativeBridge.java`、`MainActivity.java`、`MobileUi.java`、`NetworkTunnelDialogs.java`、`session/SessionActivity.java`、`qr/QrScannerActivity.java`、`storage/SecureCredentialStore.java`；`scripts/build-android.sh`。
4. 阅读 WP-09、WP-15 的交付记录，取得调用示例与公开接口。
5. 在 `docs/account/09-work-packages.md` 确认 WP-09、WP-15 已完成。未完成则停止并说明。

## 目标

Android 应用可登录账号（首选扫码）、查看「我的设备」，并一键直连同账号设备。本工作包只做主控，被控在 WP-18。

## 范围

- `rust-jni/src/account_bridge.rs`：用 `dlsym` 取得 `qd_account_start`、`qd_account_request`、`qd_account_stop`，实现 `AccountBridge`。库未加载或符号缺失时返回明确错误。
- `rust-jni/src/lib.rs`：
  - 导出 `accountCommand`。它转发任意桥接请求并原样返回响应。
  - 主控启动配置支持 `qd:` 目标。由 Rust 完成线路执行（`lan`、`line`）与握手，凭据以 `full` 作用域进入现有会话；重连先复用凭据；会话结束关闭转接口并上报。
  - 端口映射命令支持 `full` 作用域凭据。
  - 会话事件里带上实际线路，供界面显示。
- `core/NativeBridge.java`：`accountCommand(String)`。
- `account/AccountManager.java`：启动内核（存储密钥存入 `SecureCredentialStore`，状态目录 `files/account/`）、按 `rev` 轮询、前后台切换调用 `account.setForeground`。能力标记在本工作包为 `viewer`、`qdax1`。
- `account/AccountActivity.java`：服务器地址与指纹确认；「扫码登录」（`QrScannerActivity` 先识别登录链接，确认后登录）；账号密码与两步验证；设备码登录；已登录后的账号信息、设备管理、为其他设备确认设备码、网页管理、退出登录。文案按 07 § 8。
- `MainActivity.java`：「设备」页顶部的「我的设备」分区；「设置」里的「账号」入口。未登录时不显示分区。
- `session/SessionActivity.java`：`qd:` 目标的启动参数、连接中与失败提示、「连接详情」里的实际线路。
- 可选内置默认服务器地址：构建脚本读取可选环境变量 `QUIETDESK_ACCOUNT_SERVER` 写入应用配置。

## 不在范围内

- 被控端改动（WP-18）。
- 验证码模式与平台中继（WP-28）。
- 账号线路的管理界面（WP-35）。

## 验收

- `(cd windows && cargo fmt --check)`；`source scripts/android-toolchain.sh` 后对 `aarch64-linux-android` 的 Clippy 通过；`(cd windows && cargo test --locked -p quietdesk-core)` 通过。
- `./scripts/build-android.sh all` 成功，APK 的对齐与签名校验通过，`libquietdesk_tailnet.so` 导出三个账号符号。
- `./scripts/run-mobile-interop-checks.sh` 通过，新增 Android 账号场景：经 JNI 动态库用真实内核与真实账号服务完成登录链接登录、同账号直连 macOS 核心被控夹具、端口映射、被移除后清除本机数据。原有场景数量不减少。
- 在 Android 模拟器里对合成回环被控走查并截图：未登录、扫码确认、已登录、我的设备各状态、连接中、连接详情。说明真机相机与厂商差异未验证。
- 未登录时「设备」「设置」的现有内容不变。

## 交付

1. 分支 `account/wp-16-android-viewer`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；模拟器截图路径与真机未验证项。
