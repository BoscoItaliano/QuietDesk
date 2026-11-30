# iOS 与 Android 实施状态与真机验收

iOS/iPadOS 17+ 作为控制端。Android 10+（API 29）可作为控制端或共享屏幕的被控端。两端使用各自的原生界面和媒体 API，复用 QuietDesk 桌面协议。使用入口见 [移动端使用指南](mobile.md)，构建命令见 [开发与验证](development.md)。

## 架构与分发

| 层 | iOS/iPadOS | Android |
| --- | --- | --- |
| 前端与平台接口 | [QuietDeskMobile](../ios/QuietDeskMobile) 使用 SwiftUI、UIKit 与系统相机，VideoToolbox 解码、`AVSampleBufferDisplayLayer` 上屏、`AVAudioEngine` 播放。 | [android/app](../android/app) 使用 Java 原生 View、Camera2 + `ImageReader`、`MediaCodec` + `SurfaceView`，音频播放用 `AudioTrack`。Host 另接 `MediaProjection` 前台服务、录音采集与无障碍。 |
| 桌面协议 | 根目录 [QuietDeskCore](../Sources/QuietDeskCore) 的 Swift 代码，复用 Network.framework、媒体会话和中继桥。 | [android/rust-jni](../android/rust-jni) 通过 [quietdesk-core](../windows/core) 复用 Rust + OpenSSL、分片与纠错、Opus、中继和映射。 |
| 内置网络 | [tailnet/mobile](../tailnet/mobile) 的 Go 静态库与私有回环代理。 | 同一 Go 节点编成 `libquietdesk_tailnet.so`，JNI 接入内置节点和回环桥。 |
| 分发 | arm64 无签名 IPA。项目按默认应用 Keychain、本地网络隐私声明和进程内 Tailnet 设计。用户的重签安装流程另行验收。 | arm64-v8a 和 universal 签名 APK。APK 平台签名、ZIP/ELF 的 16 KB 对齐与更新清单分别验证。 |

## M-WP0–M-WP8

| 工作包 | 已落地行为 | 现有证据与验收点 |
| --- | --- | --- |
| M-WP0 桌面连接二维码（`c69e97a`） | macOS、Windows 离线生成 `quietdesk://` 二维码，支持候选地址切换与失焦收起。Windows 支持粘贴连接串，移动端支持离线扫码或粘贴。 | Swift/Rust 邀请串、矩阵与 Vision 光学夹具已有记录。距离、反光和实际相机对屏扫码待验。 |
| M-WP1 移动核心与构建（`42a410d`） | iOS 工程含设备/模拟器构建，Android 通过 JNI 连 Rust 协议栈。回环夹具可独立构建或运行。 | Swift/Rust 会话和打包验证覆盖代码接线。无签名 IPA 仍需重签才能在设备上安装。 |
| M-WP2 直连画面与记录（`50cdb91`） | 手动/扫码建记录，保存凭据，支持局域网发现和 Wake-on-LAN。接入硬解画布、DTLS 媒体/TCP 回退与重连。后台释放输入并按会话能力暂停。 | 有回环与模拟器/模拟设备路径。实际解码吞吐、刷新率、后台恢复和网络切换待验。 |
| M-WP3 触控与外设（`4b6279e`） | 两种触控模式、局部缩放平移、独立光标 PNG、粘滞修饰键、系统输入法提交及 `typeTextV1`。iPadOS 支持 GameController 键鼠和指针锁定，Android 支持捕获实体指针及滚轮。 | 光标、相对增量、快捷键和中文提交有互通夹具覆盖，系统候选词、触感与实体外设待验。后续交互改动见下文。 |
| M-WP4 音频、多屏、会话工具与剪贴板（`79cde11`） | 支持 48 kHz 双声道 Opus 播放、协商切屏、可用画质与仅观看、远端会话效果/解锁。按需收发文字、图片与文件。接收文件逐次确认后落盘。 | 使用协议夹具验证请求及结果，实际功能取决于宿主广告的能力。文件选择器行为、媒体路由与音画同步待验。 |
| M-WP5 自托管中继与打洞（`96a309d`） | Swift `RelayViewerBridge` 和 Rust `RelayViewerBridge` 负责节点 TLS、叶证书固定、`QDR1` 与 `QDP1`。移动端中继验活可读取鉴权状态、版本等节点信息。 | 真实 Go 中继程序在本机回环夹具覆盖证书、租约、打洞升级与回落。公网、移动网及 P2P 稳定性待验。 |
| M-WP6 双节点与映射（`3f074a4`） | 官方 Tailscale 和自建 Headscale 可同时运行，节点表和已配对连接参与选路。iOS/Android 可作为 TCP 映射控制端，经直连、Tailnet 或支持的中继路由访问 Mac 的映射服务。 | Go/移动回环、直连与中继映射和静态库/共享库打包已有记录。实际网页登录、两个真实账号并发、DERP 切换与长会话待验。 |
| M-WP7 更新与包（`e3ee816`、`0632306`） | 按 iOS/Android 平台域验签 Ed25519 清单。iOS 检查并提供无签名 IPA 下载入口。Android 校验并在空闲时下载，交给 `PackageInstaller.Session` 安装。发布工作流包含 IPA、APK 与各自的签名清单。 | 归档、跨系统清单防重放与 APK 签名已有检查。真机侧载/重签、系统安装确认与跨版本升级待验。 |
| M-WP8 Android 被控（`0a8176f`） | 前台 `MediaProjection` 连接 `MediaCodec` 输入 Surface 编码 H.264，按需请求 IDR，音频可通过 `AudioPlaybackCapture` 回传。无障碍执行当前批准的手势、焦点文本与全局动作。可直接连接或通过配置好的自托管中继注册及打洞。 | Android 宿主 JNI 与 iOS 控制端合成回环覆盖了媒体、输入和撤销控制。真实录屏、可捕获音源、受限设置与无障碍厂商差异待验。 |

Android 宿主的归属是 [HostSharingActivity.java](../android/app/src/main/java/local/quietdesk/mobile/host/HostSharingActivity.java)、[HostCaptureService.java](../android/app/src/main/java/local/quietdesk/mobile/host/HostCaptureService.java) 与 [host_bridge.rs](../android/rust-jni/src/host_bridge.rs)。它的共享入口使用配对码，宿主的 Tailnet 发布和首次审批服务仍属于桌面路径。双节点和映射在移动端由控制端使用。iOS 产品范围为控制端。网络与权限细节见 [中继协议](relay-protocol.md)、[内置 Tailscale](tailscale.md) 和 [权限流程](permission-flow.md)。

## 后续落地

- 首帧独立光标（`2ef35a9`、`a535072`）。控制端在支持初始光标协商的 macOS 宿主首条设置中请求不采集宿主指针，再绑定实际媒体流。Android 的 Rust Viewer 和 iOS 的 Swift Viewer 都参与，旧宿主在开流后协商。见 [独立光标](independent-cursor.md)。
- 输入对齐（`5618959`）与最近解码画面（`d534156`）。两端处理触控板/触屏、点击与滚动、实体键鼠和宿主桌面动作，Android 还修复了解码/上屏的最新帧选择以及参考帧恢复。
- 首次连接审批（`604804d`）。手机可免输入宿主共享配对码申请连接 macOS/Windows，双方核对同一校验号并确认。批准凭据绑定该设备记录，之后按专用 PSK 连接。iOS 存默认应用 Keychain，Android 存经 AndroidKeyStore 加密的授权记录。被控端可撤销。见 [本机凭据](local-credentials.md)。
- 品牌与会话 UI（`5d73649`、`a9fbe53`、`7de4a96`）。移动包复用 Mac 品牌图标。会话改为无顶栏黑底画布，扁平工具栏竖屏在下、横屏在右，窗内操作面板提供连接行、操作按钮、触控切换及「显示」「安全」「更多」「系统快捷操作」「连接详情」。键盘有输入法页、两页电脑键盘与组合键模式。触屏模式提供虚拟鼠标，指针模式提供按钮与滚轮辅助。显示和启用条件来自会话实际状态。
- 远端系统操作（`e841bf5`）。移动端按宿主能力在会话内发即时锁屏、重启和关机。macOS 与 Windows 宿主实现三项，Android 宿主实现锁屏。重启和关机先二次确认，宿主错误会显示在会话。macOS 的 `loginwindow` 自动化授权需在宿主完成，参见 [权限流程](permission-flow.md)。

## 验收与取证

[构建与检查记录](../BUILD-AND-CHECKS.md) 在 `1c49ad5` 记录了移动互通 17 项、Windows 互通 63 项、远端桌面动作 16 项，以及四端应用包的检查。移动界面的 16 个状态分别在 Android 模拟器和 iOS Simulator 使用合成回环宿主走查，宿主记录请求并拒绝指定请求，实际系统动作由隔离夹具代替。iOS 软件键盘未出现在该次模拟器走查中。

仍需在物理设备上验证下列场景。

1. iPhone/iPad 重签和冷启动、应用 Keychain 保存后的重连、系统输入法候选词、实体键鼠/触控板与指针锁定。Android 验证同签名 APK 的安装确认、升级后数据留存、16 KB 页加载和系统音频焦点。
2. 手机和平板真实扫码、双触控模式、旋转、工具栏全屏恢复、后台前台切换、关窗输入释放、包内品牌图标和小屏布局。
3. Android 宿主系统录屏确认、共享终止、Android 13+ 受限设置与服务真实连接、仅观看和撤销控制。验证实际画质、可捕获音频和宿主锁屏。
4. 与 macOS/Windows 分别验首次确认、宿主撤销、再次申请和已授权重连。以实际设备单独验证立即锁屏、正常重启、关机、权限拒绝及相应反馈。
5. 跨路由器、跨运营商蜂窝、IPv4/IPv6 与上下行切换，记录是否使用直连、`QDP1`、普通中继、TCP 或 Tailnet P2P／DERP。用真实 Tailscale 和 Headscale 登录，验证映射及两节点并发下的选路。

上游源码入口、单项脚本与诊断方法见 [开发与验证](development.md) 和 [性能诊断](performance-diagnostics.md)。
