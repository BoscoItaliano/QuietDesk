# iOS 与 Android 端实施方案

本文件供接手实现的 agent 与维护者排期使用，结构与约束对齐 `AGENTS.md` 和 [windows-plan.md](windows-plan.md)。它**自包含**：不依赖 `work/` 下的任何临时文件。

- 一次领取并完成一个工作包（下称 `M-WP`），按第 4 节的依赖顺序推进。
- 每个 `M-WP` 完成并通过全部针对性检查与回归检查后，单独提交到本地 `main`（如在特性分支开发则验证后合并进本地 `main`），更新第 1 节状态表与 `BUILD-AND-CHECKS.md`，**未经用户明确要求禁止推送远端**。

## 1. 状态

| WP | 内容 | 规模 | 状态 |
| --- | --- | --- | --- |
| M-WP0 | 桌面端纯本地 `quietdesk://` 连接二维码（macOS 与 Windows 共享页离线生成、支持局域网与 Tailscale/Headscale 地址切换、防窥自动收起，Windows 控制端支持粘贴邀请串） | 小 | 已完成（`c69e97a`），双端互通与光学解码检查通过；真实 Windows 窗口表现待实机确认 |
| M-WP1 | 双端核心底座与构建脚手架（`QuietDeskCore` iOS 编译适配、`ios/` 无签名 IPA 工程骨架、`android/` + `rust-jni` 工程骨架、macOS 双向互通检查夹具） | 中 | 已完成（`42a410d`），iOS 模拟器与无签名 IPA、`arm64-v8a`/`x86_64` APK 及双向互通检查通过 |
| M-WP2 | 直连远控画布与硬件解码（设备管理、凭据安全存储、相机离线扫码、Bonjour 发现；iOS `VideoDecoder` + `AVSampleBufferDisplayLayer`、Android `MediaCodec` + `SurfaceView` 低延迟硬解、断线自动重连、切后台自动暂停） | 大 | 已完成（`50cdb91`），双端构建、离线二维码灰度解码及暂停/释放输入/断线重连互通检查通过；实机相机与硬解帧率待真机确认 |
| M-WP3 | 触控交互、软键盘与平板外设（虚拟触控板模式 + 独立即时光标本地合成、直接触屏模式、画布捏合缩放；粘滞修饰键工具栏、`typeTextV1` 中文输入融合、安全键入密码；iPadOS 妙控键鼠与 Android 外接物理键鼠适配） | 大 | 已完成（`4b6279e`），双端构建、即时光标 PNG 投递、粘滞快捷键、相对鼠标与 `typeTextV1` 中文键入互通检查通过；实机触感与外设待真机确认 |
| M-WP4 | 远端音频、多显示器、会话效果与按需剪贴板/文件（48 kHz Opus 播放与路由切换、实时切屏、画质与自适应上限、被控静音/黑屏遮罩/断开锁屏、按需文字/图片剪贴板与多文件逐次确认落盘） | 大 | 已完成（`79cde11`），双端构建、48 kHz Opus 解码播放、切屏、被控效果/锁屏解锁及按需剪贴板/文件落盘互通检查通过；实机音频路由与外设待真机确认 |
| M-WP5 | 自托管中继与 NAT 打洞（必选：iOS 接入 `RelayViewerBridge` + `QDP1` 打洞与线路测速；在 `windows/core` 实现 Rust 版中继客户端与打洞，Android 与 Windows 共同复用） | 大 | 已完成（`96a309d`），双端构建、中继叶子证书指纹探测与锁定、错误证书拦截、`automatic` 自动降级及双向 `QDP1` 打洞升级（Rust 控制端 ↔ Swift 被控端）互通检查通过；公网跨运营商 NAT 穿透待实网确认 |
| M-WP6 | 内置官方 Tailscale / 自建 Headscale 与端口映射（必选：`tailnet/mobile` 进程内 `c-archive` / `c-shared` 库化封装，双节点同时在线与自动选路；双端 TCP 端口映射） | 大 | 已完成（`3f074a4`），Go 双节点并发测试、iOS 零受限权限静态链接与 Android 16KB 对齐 `c-shared` 打包、双端 `quietdesk-mapping/1` 直连与经中继端口映射（13 项互通检查）全部通过；实机网页登录与 DERP 切换待真机确认 |
| M-WP7 | 应用内更新、打包签名与发布闭环（iOS 产出零受限权限的无签名 `.ipa` 并支持 Ed25519 更新清单检查提示；Android 产出签名 `.apk` 并支持 Ed25519 清单验签下载与系统安装升级） | 中 | 已完成（`e3ee816`），双端构建、Ed25519 跨系统前缀域隔离验签、APK SHA-256 校验、iOS 零受限权限审计与 15 项互通检查全部通过；真机 `PackageInstaller` 升级弹窗待实机确认 |
| M-WP8 | Android 被控端（二期扩展：`MediaProjection` 屏幕硬件编码、`AudioPlaybackCapture` 系统声音回传、`AccessibilityService` 免 Root 触控/手势/全局动作注入与侧载权限引导） | 特大 | 已完成（`0a8176f`），Android 被控端中继注册、`QDP1` 打洞升级、H.264 + 48 kHz Opus 推流及三重门控手势/`typeTextV1`/全局动作（16 项互通检查）与双架构 APK 构建全部通过；真机录屏弹窗与 Android 13+ 受限设置开启流程待实机确认 |

## 2. 已确认的产品与工程决策

1. **主/被控演进顺序**：优先完成 **iOS/iPadOS（17.0+）与 Android（API 29+ / Android 10+）完整控制端（Viewer）**（`M-WP0`–`M-WP7`），控制端闭环后再实施 **Android 被控端（Host）**（`M-WP8`）。iOS 因系统沙盒禁止跨应用注入触控且无签名侧载包在个人免费证书重签下无法使用跨进程 `App Groups`，不做跨应用被控端。
2. **公网连接能力双必选**：**自托管中继（含 `QDP1` 打洞）** 与 **内置官方 Tailscale / 自建 Headscale** 均为必选交付项。
3. **纯本地连接二维码**：桌面端（macOS 与 Windows）新增纯本地离线渲染的「显示 `quietdesk://` 连接二维码」入口，不修改网络线格式、不经过任何外部服务器，供手机扫码直连。
4. **分发形态与签名更新约束**：
   - **iOS / iPadOS**：无付费 Apple 开发者账号，构建产物为**未签名 `.ipa`**（`outputs/ios/QuietDesk-<版本>-iOS-unsigned.ipa`）。全栈设计必须做到**零付费受限 Entitlement 依赖**（不使用 `NetworkExtension`、不使用 `App Groups`、不依赖付费 `com.apple.developer.networking.multicast`），保证用户通过 TrollStore 或个人免费 Apple ID（AltStore / SideStore / Sideloadly / Xcode）重签后所有核心功能完整可用。
   - **Android**：首发以 **GitHub Releases 签名 APK** 为主，内置现有 `Resources/update-feed.json` 公钥体系的 **Ed25519 清单验签自动检查与下载安装更新**（`QuietDesk-android-update.json`）。签名私钥与口令严格通过仓库外配置或环境变量提供，绝不写入仓库、日志或源码包。

## 3. 架构与复用准则

1. **双原生 UI + 就地双核心复用（禁止引入第三方跨端运行时）**：
   - **iOS / iPadOS**：SwiftUI + UIKit 手势/渲染画布，通过本地 Swift Package 直接复用根目录 `Sources/QuietDeskCore`（TLS 1.2 PSK、DTLS 1.2 PSK、FEC、`MediaSession`、`VideoDecoder`、`RelayViewerBridge`、`RelayPeerPath`、`PortMappingViewer`、`RouteQualityBenchmark`、`ClipboardTransfer`）。
   - **Android**：Kotlin + Jetpack Compose + `SurfaceView` / 异步 `MediaCodec` + `AAudio`，通过 `android/rust-jni` 复用 `windows/core`（`quietdesk-core` Rust crate：OpenSSL TLS/DTLS-PSK、媒体重组、FEC、Opus、光标、剪贴板、键鼠映射）。在 `windows/core` 新增的协议能力（如中继、邀请串解析、二维码矩阵）由 Windows 与 Android 共享并统一编写单元测试。
   - **内置 Tailscale / Headscale**：桌面端保留 `tailnet/main.go` 子进程模式不变；新增 `tailnet/mobile` 进程内库模式（iOS 编译为 `QuietDeskTailnet.xcframework` 静态库，Android 编译为 `libquietdesk_tailnet.so` 动态库），基于用户态 `tsnet` 在进程内绑定 `127.0.0.1` 随机端口桥接，无需系统 VPN 权限。
2. **协议与安全红线**：
   - `Sources/QuietDeskCore` 是协议唯一事实来源。新增或扩展本地辅助格式（如 `ConnectionInvitation` 支持 `tailscale:` / `headscale:` 地址）必须保持向后兼容，旧格式行为逐字节不变。
   - 不引入明文传输或跳过证书/PSK 校验的调试路径；日志严禁输出配对码、地址、剪贴板正文、按键、令牌或私钥。
   - 移动端**禁止后台轮询系统剪贴板**（避免触发 iOS 16+ 粘贴通知横幅与 Android 10+ 焦点限制），统一使用 `onDemandClipboard` 按需操作。
   - 权限、连接方式（UDP/TCP/中继/P2P/DERP）、帧率与流量指标必须绑定真实运行态，严禁伪造（如 iOS 无付费 `multicast` 权限导致 `255.255.255.255` 受限广播返回 `EPERM/EACCES` 时如实报错提示，不显示唤醒已发出）。
3. **验证与隔离**：
   - 严禁触碰用户本机正在运行的生产版 QuietDesk、真实剪贴板、钥匙串、登录项或 `5908` 端口。
   - 中间构建缓存统一放入 `work/`，交付安装包与清单放入 `outputs/`。
   - 新增 Rust 依赖必须执行 `python3 scripts/check-cargo-lock-age.py` 校验发布时间满 7 天，并提交 `Cargo.lock`，构建一律携带 `--locked`。

## 4. 工作包详细规格

依赖关系：`M-WP0` 独立先行；`M-WP1 → M-WP2 → M-WP3 → M-WP4`；`M-WP5` 与 `M-WP6` 依赖 `M-WP2`；`M-WP7` 收口控制端交付；`M-WP8` 在控制端完成后独立推进。

### M-WP0 桌面端纯本地连接二维码

**目标**：让 macOS 与 Windows 被控端无需借助任何外部服务即可在本地展示 `quietdesk://` 连接二维码，支持切换本机局域网地址与已在线的内置 Tailscale / Headscale 地址，同时支持 Windows 控制端直接粘贴 `quietdesk://` 连接信息自动填表。

**要做的事**：

1. **连接邀请串扩展与对齐**：
   - `Sources/QuietDeskCore/ConnectionInvitation.swift`：保留原有 IPv4、`[IPv6]`、主机名规则不变，新增对 `tailscale:100.x.y.z` 与 `headscale:100.x.y.z`（经 `TailnetAddress.parsed` 校验属于 `100.64.0.0/10`）的规范化生成与解析支持，文本形式为 `quietdesk://tailscale:100.x.y.z:5908#<配对码>`（大小写不敏感读取，规范化小写前缀输出）。拒绝非法的 `[tailscale:...]` 括号混用或非 CGNAT 地址。
   - `windows/core/src/pairing.rs`（或新模块 `invitation.rs`）：移植与 Swift 完全一致的 `ConnectionInvitation`（生成、解析、IPv4/IPv6/主机名/`tailscale:`/`headscale:` 规范化与 512 字节上限校验），以及纯 Rust 离线 QR 码布尔矩阵生成函数（基于成熟纯算法库或内置 ISO/IEC 18004 Byte 模式纠错等级 M 生成器，零网络、零系统新 DLL）。
2. **macOS 界面接入**：
   - `Sources/QuietDesk/SharingView.swift`：在「连接信息 → 本机地址」的「复制连接信息」按钮旁新增「显示二维码」按钮；合并本机局域网候选地址与当前在线的官方 Tailscale（`tailscale:100.x.y.z`）/ 自建 Headscale（`headscale:100.x.y.z`）地址供一键切换；使用系统原生 `CoreImage`（`CIQRCodeGenerator`）生成无模糊邻近采样的清晰二维码 Sheet/Popover；当切换标签页、窗口进入后台、关闭弹窗或更换配对码时立即关闭二维码防窥。
   - `Checks/ConnectionInvitationChecks.swift` 与 `AppChecks/ConnectionEntryChecks.swift`：补充 `tailscale:` / `headscale:` 邀请串往返、非法串拒绝及粘贴自动切换直连策略检查。
3. **Windows 界面接入**：
   - `windows/app/src/win/ui.rs`：在共享区域增加「显示二维码」按钮，弹出模态纯本地 GDI 绘制二维码窗口（支持在可用局域网 IPv4 与在线 Tailscale/Headscale 地址间切换）；在控制端地址与配对码输入框支持粘贴 `quietdesk://...` 邀请串自动拆分填入地址、端口和配对码。
   - `AppChecks/WindowsInteropChecks.swift`（或 `quietdesk-core` 单测）：核对 Swift 与 Rust 两侧生成的邀请串互解一致。

**完成标准**：`scripts/run-all-checks.sh` 相关检查、`cargo test`、两处 `clippy`、`scripts/run-windows-interop-checks.sh`、`scripts/run-windows-wine-checks.sh` 及 `scripts/build-windows.sh` 全部通过。

### M-WP1 双端核心底座与互通脚手架

**目标**：打通 iOS 与 Android 工程编译链路、打包脚本和与 macOS 真实现的自动化互通检查，桌面端零回归。

**要做的事**：

1. `Package.swift` 与 `Sources/QuietDeskCore`：为库目标补充 iOS 17+ 编译兼容（处理 `CoreAudioTypes` 条件导入与 `#available(macOS 15.5, iOS 18.5, *)` 等少量平台守卫），确保 `swift build`（macOS）与 `xcodebuild -sdk iphonesimulator` / `iphoneos` 均零警告通过。
2. `ios/`：创建原生 `QuietDeskMobile` 工程（iPhone + iPad Universal，最低 iOS 17.0，无付费 Entitlements），本地引用根目录 `QuietDeskCore`；编写 `scripts/build-ios.sh` 支持模拟器编译检查与构建 `outputs/ios/QuietDesk-<版本>-iOS-unsigned.ipa`。
3. `android/`：创建 Gradle Kotlin + Jetpack Compose 工程（`minSdk = 29`，`targetSdk = 35`）与 `android/rust-jni` crate（引用 `../../windows/core`，实现 `ViewerPlatform` 桥接接口）；编写 `scripts/build-android.sh`（集成 Android NDK / `cargo` 交叉编译 `aarch64-linux-android`、`x86_64-linux-android` 与 APK 构建）。
4. `AppChecks/MobileInteropChecks.swift`：验证 iOS 核心配置与 Android Rust JNI 核心针对真实 macOS `Peer` / `MediaSession.host` 完成 TLS-PSK 握手、`Hello` 能力协商与基础帧接收。

### M-WP2 直连远控画布与硬件解码

**目标**：双端完成连接记录管理、离线相机扫码、安全凭据存储与低延迟视频硬解上屏。

- **连接与安全存储**：支持手动输入、粘贴 `quietdesk://`、相机离线扫描二维码（iOS `AVCaptureSession`、Android CameraX 本地解码）、局域网 Bonjour 发现；配对码分别存入 iOS 默认应用 Keychain（无需 Keychain Sharing 权限）与 Android Keystore AES-GCM 加密存储（关闭系统云备份）。
- **硬解与渲染**：iOS 复用 `VideoDecoder` + `AVSampleBufferDisplayLayer` + `LatestFrameMailbox`（支持 H.264 / HEVC / 硬件 HEVC 4:4:4 与 ProMotion 120Hz）；Android 使用 Direct `ByteBuffer` + 异步 `MediaCodec`（`KEY_LOW_LATENCY = 1`）直出 `SurfaceView`；完整支持 DTLS 1.2 PSK 数据报分片、NACK 补传、Reed-Solomon FEC 与 TCP 自动回退。
- **生命周期**：遵守 `RetryBackoff` 断线重连策略；应用退入后台时立即发送 `releaseInput` 并在宽限后发 `sessionPauseRequest` 省流省电，回到前台自动恢复或重连。

### M-WP3 触控交互、软键盘与平板外设

**目标**：让手机小屏单手可控、平板外接键鼠具备原生桌面级体验。

- **双触控模式**：虚拟触控板模式（默认，本地顶层合成 `CursorShape` 即时光标，单指相对移动、轻点左键、双指轻点右键、双击拖动/长按震动拖拽、双指带惯性相位滚动、双指捏合最高 5× 放大画布）与直接触屏模式一键切换。
- **键盘与输入法**：悬浮快捷栏提供粘滞修饰键（`⌘` / `⌃` / `⌥` / `⇧`）、`Esc`、`Tab`、方向键、`F1–F12` 与系统动作；ASCII 单键及快捷键发 `RemoteInput`，软键盘多字符/中文词组确认上屏在协商 `typeTextV1` 时自动走消息 46 `TypeTextRequest`；提供独立不经剪贴板的「模拟键入密码」面板。
- **外接键鼠**：iPadOS 支持 `GCKeyboard`、`GCMouse` 与 `UIPointerLockState`（`relativeMouseV1`）；Android 支持 `OnCapturedPointerListener` 指针锁定、侧键与物理扫描码转换。

### M-WP4 远端音频、多屏、会话效果与剪贴板/文件

- **远端系统音频**：48 kHz 双声道 Opus 低延迟播放（iOS `AudioToolbox` + `AVAudioEngine`，Android `quietdesk-core` `libopus` + `AAudio`），妥善处理静音开关、蓝牙耳机切换与通话音频焦点抢占。
- **会话控制**：支持会话内无缝切换远端显示器（`displayControl`）、实时调节分辨率/帧率/码率上限与仅观看锁定、远端桌面动作（空间切换 / Mission Control / `Win+Tab`）、被控端静音/黑屏遮罩/断开后立即锁屏（`sessionEffects`）及远端锁屏密码解锁（`sessionUnlockV1`）。
- **按需剪贴板与文件**：严格基于 `onDemandClipboard` 手动触发收发文字与图片；支持从系统文件选择器/相册/平板分屏拖拽发送文件，接收远端文件时逐次弹窗展示名称与大小，用户确认后落盘至沙盒文件目录。

### M-WP5 自托管中继与 NAT 打洞（必选）

- **iOS**：接入 `QuietDeskCore` 的 `RelayViewerBridge`、`RelayNodeCertificate`（证书固定）、`RelayPeerPath`（`QDR1` 封装与 `QDP1` P2P 打洞）及线路质量测速（`RouteQualityBenchmark`）。
- **Rust 共建与 Android/Windows 接入**：按 [relay-protocol.md](relay-protocol.md) 在 `windows/core` 实现中继节点证书固定 TLS 通道、设备连接、UDP lease（`QDR1` HMAC-SHA256 封装与 64 窗口防重放）及 `QDP1` HKDF-SHA256 候选打洞，通过针对 `relay/` 真节点的互通测试后接入 Android 控制端（并可同步供 Windows 使用）。
- **移动网络切换**：监听 Wi-Fi 与蜂窝网切换，平滑触发路径恢复或中继重连。

### M-WP6 内置 Tailscale / Headscale 与端口映射（必选）

- **`tailnet/mobile` 进程内桥接**：抽取 `tailnet/` 核心节点逻辑为可嵌入 Go 包，分别构建 iOS `QuietDeskTailnet.xcframework`（`c-archive`）与 Android `libquietdesk_tailnet.so`（`c-shared`）；支持官方 Tailscale 与自建 Headscale 同时在线、自动选路回退、P2P/DERP 区域状态显示及 Web 登录授权（`ASWebAuthenticationSession` / Android Custom Tabs）；未启用零驻留，启用时设置 `debug.SetMemoryLimit` 控制内存。
- **TCP 端口映射**：iOS 复用 `PortMappingViewer`，Android 在 `windows/core` 实现 `quietdesk-mapping/1` ALPN 通道（M-WP6 与 Windows WP12 共享核心），支持在手机/平板本地回环端口映射访问远端内网服务。

### M-WP7 应用内更新、打包签名与发布闭环

- **iOS**：完善 `scripts/build-ios.sh` 产出无签名 `.ipa` 及 `SHA256SUMS`，静态校验 `Info.plist` 与二进制不包含任何付费受限 Entitlement；接入 `UpdateManifest` Ed25519 验签检查 `QuietDesk-ios-update.json` 并展示新版下载入口。
- **Android**：完善 `scripts/build-android.sh` 支持仓库外签名配置产出 `arm64-v8a` / `x86_64` APK 与 Ed25519 签名的 `QuietDesk-android-update.json`；应用内实现手动检查、每日自动检查及非远控空闲时下载验签并调起 `PackageInstaller` 升级。

### M-WP8 Android 被控端（二期扩展）

在 `M-WP0`–`M-WP7` 全部完成后实施：

1. **采集与硬件编码**：通过 `MediaProjectionManager` + `ForegroundService(foregroundServiceType="mediaProjection")` 创建虚拟显示层直连硬件编码 `MediaCodec`（H.264/HEVC 输入 `Surface` 零拷贝编码，支持按需关键帧 `PARAMETER_KEY_REQUEST_SYNC_FRAME` 与动态码率调节）；Android 10+ 可选启用 `AudioPlaybackCapture` 采集系统声音经 `quietdesk-core` Opus 编码发送。
2. **免 Root 无障碍控制注入**：实现独立受控的 `AccessibilityService`，仅在共享开启且控制端获准控制时激活；将 `RemoteInput` 映射为 `dispatchGesture`（点击、长按、拖拽轨迹、双指缩放滚动）与 `performGlobalAction`（返回、主页、最近任务、通知栏、锁屏），文本键入结合焦点节点 `ACTION_SET_TEXT` / 输入剪贴辅助；提供清晰的权限真实生效状态检测与 Android 13+「受限制的设置」开启引导，绝不伪造已授权状态。
3. **接入 `HostPlatform`**：复用 `windows/core/src/host.rs` 的完整被控端会话状态机、中继注册与内置 Tailscale 端口发布，实现 Mac / Windows / iOS / Android 全向控制 Android 设备。
