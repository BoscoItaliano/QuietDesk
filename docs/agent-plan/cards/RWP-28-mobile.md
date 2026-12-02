# RWP-28 移动技术员

在启用了临时协助的账号服务器登录后，iPhone 和 iPad 从 **账号 → 临时协助** 进入，Android 从 **设置 → 账号 → 临时协助** 进入。可以领取求助者发来的码，也可以生成邀请，让求助者在 Windows 或 Mac 临时求助端领取。求助者先在现场同意观看。连接后，求助者可以单独授予和收回键鼠控制。进入后台或按下「结束协助」会停止本地连接。再次连接需要新邀请。

两端使用 Go 桥的 `assist.invitation.new` 和 `assist.device.request`，通过服务端发出的短时中继票据和每次协助独立的传输密钥建立桌面连接。RWP-18 快照必须与本次中继会话绑定。键鼠入口同时受本地租约与当前快照约束。各平台只有视频和经批准的键鼠入口。听音频、剪贴板同步、文件、端口映射、桌面管理、配对保存和自动重连属于普通会话。

- Apple 协调器为 `ios/QuietDeskMobile/MobileAssistance.swift`，会话界面为 `MobileAssistanceView.swift`。协调器复用移动视频邮箱、VideoToolbox 和现有键鼠视图。
- Android 的 `AssistanceActivity` 复用触控和 MediaCodec，`android/rust-jni/src/assistance.rs` 管理协助路由、租约、快照和允许发送的消息。应用软键盘发送可映射为键盘事件的 ASCII 字符，外接键盘走现有按键映射。

## 验收步骤

- 运行 `scripts/run-mobile-assistance-checks.sh`。它在 macOS 上运行 Apple 移动协调器、真实 Go 账号桥、隔离账号服务和签名 TLS 中继。Rust 求助端使用合成画面及键鼠记录。该测试覆盖两种起始方向、拒绝、重复领取、确认超时、退出账号、仅观看、单独控制、撤回控制和结束时清空媒体。账号轮询阻塞用例在求助端租约仍有效时，验证移动端本地租约到期关闭。
- 给名为 `QuietDesk_RWP28` 的独立 AVD 安装通过 `QUIETDESK_ANDROID_APPLICATION_ID=local.quietdesk.mobile.rwp28 scripts/build-android.sh arm64` 构建的预览 APK，再运行 `scripts/run-mobile-assistance-checks.sh android`。可通过 `QUIETDESK_ASSIST_ANDROID_SERIAL` 指定设备，默认使用 `emulator-5584`。检查通过正常界面登录、领取及拒绝、生成邀请、横竖屏、首帧、键鼠授权及撤回和返回桌面后的会话关闭。测试会清理预览 APK 的账号数据。
- 使用独立 bundle ID 或 application ID 安装移动构建。用同一隔离服务器和虚构账号，在 iPhone、iPad 及 Android 横竖屏各跑一次。分别与 Windows 和 Mac 临时求助端互连，现场批准观看前点击移动端，批准观看后尝试点击和按键，分别观察求助端键鼠事件计数。授予键鼠控制后确认输入到达，撤回后再试并确认画面仍更新。
- 保持中继连通并单独阻断账号服务的状态轮询，请求在途超过租约时确认移动端关闭画面及控制。另跑求助端拒绝、重复领取、后台切换、退出或更换账号、双方分别结束。最后用普通连接验证已有配对记录和会话入口。

回退移动平台的实现提交即可撤去相应入口。账号服务继续兼容原有求助端与技术员路径。

## 本轮验证范围

基础版本为 0.7.3。iPhone 17 Pro 和 iPad Pro 11 英寸的 iOS 26.5 隔离模拟器完成安装启动。Apple 协调器的联调在 macOS 上运行。Android API 35 的 ARM64 Pixel Tablet 独立模拟器实际走过账号、邀请、观看和输入界面。它在待同意期间旋转，随后播放首帧，并在从观看页返回桌面后关闭会话。arm64 预览 APK 验证了 v3 签名、16 KiB 对齐和 SHA-256。

本轮的求助端由 Rust 测试进程提供合成视频和输入计数。iOS/iPadOS 的完整界面操作、移动端与 Windows 或 Mac 实体机互连，以及真实截屏和系统输入权限，留待设备验收。
