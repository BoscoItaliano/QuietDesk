# Windows 实施状态与实机验收

Windows 10/11 应用以当前桌面用户身份运行，既可共享本机，也可控制兼容宿主。x64 与 ARM64 便携包和 Inno Setup 安装包已接入仓库构建流程。工作包下文按 Win32 应用的调用入口判断状态。只存在于共享 Rust crate 的能力会标明接线范围。用户入口见 [Windows 使用指南](windows.md)，命令见 [开发与验证](development.md)。

## 代码结构

| 位置 | 职责 |
| --- | --- |
| [windows/core](../windows/core) | `quietdesk-core` 提供 TLS/DTLS-PSK、会话状态机、媒体事务与反馈、输入、光标、Opus、剪贴板、邀请、首次审批和更新校验。Android JNI 与 Windows 应用共用这层。 |
| [windows/app](../windows/app) | 原生 Win32 工作台、会话窗口、Direct2D 画布。DXGI Desktop Duplication 优先，必要时用 GDI。D3D11 可做转换/缩放，Media Foundation 提供 H.264 编码与解码。WASAPI 提供采集与播放，SendInput 和 IME 路径处理输入，OLE 与 DPAPI 对接系统。 |
| [windows/probe](../windows/probe) | macOS 上的 Rust 协议互通程序。Win32 专项和真实程序的 Wine 运行另由 [wincheck.rs](../windows/app/src/bin/wincheck.rs) 与 [Wine 检查脚本](../scripts/run-windows-wine-checks.sh) 覆盖。 |
| [windows/installer](../windows/installer) 与 [tailnet](../tailnet) | 安装器、内置网络 helper 及平台打包。Windows 进程侧桥接位于 [tailnet.rs](../windows/app/src/win/tailnet.rs)。 |

## 工作包

| 工作包 | 当前实现 | 证据与后续 |
| --- | --- | --- |
| WP0 编码器首帧 | 修复 Media Foundation 低延迟路径缓冲，诊断记录采集来源、开流和编码节奏。 | `e8b0508` 的修复曾在 Parallels ARM64 Windows 11（`ff2806f`）用 DXGI 和软件编码观测，6 次开流均记录 `after 1 captured frames`。物理显卡与驱动仍待验。 |
| WP1 媒体会话 | `cc31c4a` 接入控制连接内的 `shared` 模式，后续加入独立视频和文件 TCP、DTLS UDP。以真实 IDR 解码结果完成媒体切换。 | Swift ↔ Rust 互通与历史 Wine 会话覆盖。见 [媒体传输](udp-tcp-transport.md)。 |
| WP2 独立光标 | `945008b` 接入宿主采样与控制端本地光标。Rust 控制端对支持初始协商的 macOS 宿主把请求并入首条画质确认，旧宿主保留开流后的切换。 | 首连及回退由 `a535072` 与 Rust/Swift 检查覆盖。物理机的热点、形状与双光标检查仍待验。见 [独立光标](independent-cursor.md)。 |
| WP3 重连与暂停 | `fcb8215` 接入自动重连、窗口空闲暂停和输入释放。主动结束与认证错误有独立处理。 | 回环覆盖断线、重新启动后的接续及主动结束，物理网络切换待验。 |
| WP4 多显示器 | `3567d16` 后可选共享屏、会话内切屏，失败时保留原画面或回退。 | 互通覆盖切屏和失败回滚，物理混合 DPI、旋转与热插拔待验。 |
| WP5 键鼠、输入法与设备身份 | 输入状态回执、Caps Lock/输入法切换、相对鼠标、精密滚动、手势与配对后的设备标识已接入。Windows 宿主也处理移动端发送的键码、映射修饰键、`typeTextV1` 文本和协商后的桌面操作。 | Rust 与 Win32 分开覆盖映射和回执。需要实机验证触控/触控板、蓝牙外设、IME、DPI 下的位置和失焦释放。 |
| WP6 剪贴板和文件 | 文字、图片和文件已接入，文件保留接收确认与取消。Windows OLE 文件剪贴板支持向目标文件夹粘贴。 | 有历史 Parallels ↔ macOS 混合环境落盘与 SHA-256 证据。后续占位保护的实机 Finder/资源管理器交互及两台物理机仍需复查。 |
| WP7 视频性能 | 有 D3D11 路径、低延迟硬件 H.264 MFT 编码试用、软件回退、NV12 路径、H.264 解码与每秒统计。支持协商后的码率调整与 Windows 控制端自适应。 | Win32 H.264 宿主上下文将帧率限在 60，Rust 核心能解析更高档位和 HEVC 线格式。HEVC 与超过 60 fps 的 Win32 编解码仍属扩展项，物理 GPU 路径待验。 |
| WP8 远端声音 | WASAPI loopback、远端播放、48 kHz Opus、缓冲和暂停恢复已接入。 | 双向互通与 Wine 虚拟声卡覆盖。物理声卡、蓝牙切换及长会话音画同步待验。 |
| WP9 媒体分路 | 独立视频与文件 TCP、DTLS UDP、原片补传、XOR/分块 RS、自适应帧窗口、回退恢复及已协商的 UDP 音频、光标与指针已接入。 | `1e243d1`、`c1b892e`、`4836e39`、`02c34c6`、`b6069fc` 后继续加固。旧端、丢包和中断用回环验证，实网表现待验。 |
| WP10 自托管 QuietDesk 中继 | [Rust 中继模块](../windows/core/src/relay.rs) 有 TLS、UDP 租约、`QDR1` 与 `QDP1` 实现，Android 应用已使用。 | Win32 已接入账号内核下发票据的平台中继，涵盖主控选路、被控登记、证书指纹和 UDP 媒体路径状态。自托管节点的手动设置与接入仍待实现。内置 Tailnet 的 DERP 走独立的网络路径。 |
| WP11 会话工具 | Windows 宿主启用 Unicode 模拟键入，支持切换虚拟桌面、任务视图、显示桌面、即时锁屏、重启和关机。 | 系统电源动作已到 [inject.rs](../windows/app/src/win/inject.rs)。Win32 共享端的远端锁屏解锁、断开锁屏效果、颜色遮罩、静音效果和合成画质探针没有对应接线。 |
| WP12 TCP 端口映射 | [port_mapping.rs](../windows/core/src/port_mapping.rs) 提供映射控制端并供 Android 调用。 | Win32 应用配置和运行入口，以及 Rust 桌面被控端映射服务仍待接入。协议见 [媒体传输与映射](udp-tcp-transport.md)。 |
| WP13 系统服务 | 应用运行在当前用户桌面，可请求锁屏。 | 以系统服务跨登录会话处理 UAC 安全桌面、锁屏后输入与无人登录时运行的工作包仍待实施。 |
| WP14 安装、发布与更新 | 两架构 PE 与便携 ZIP、Inno Setup、CI/Release、Windows 域 Ed25519 清单、WinHTTP 下载、空闲自更新、替换失败回滚均已实现。 | `c7ef032`、`2e19294`、`34f7dab`、`99ce018`。历史 Wine 有签名更新与回滚结果。未配置商业 Authenticode，仍需真实安装器、SmartScreen 与两架构跨版本更新验收。 |

## 二维码、首连审批与双节点

- [离线二维码弹窗](../windows/app/src/win/qr_dialog.rs) 可用局域网或当前在线的官方 Tailscale / 自建 Headscale 地址生成邀请。离开窗口或切出时收起。Windows 工作台可粘贴 `quietdesk://` 来填入地址、端口与配对码。二维码显示与粘贴由 [邀请格式](../windows/core/src/invitation.rs) 和互通检查覆盖，真实 Windows 窗口焦点、DPI 和手机对屏扫码仍待验。
- 移动控制端首次连接可以申请审批。Windows 宿主显示校验号，由双方核对并分别确认。宿主使用 [ApprovedConnections](../windows/app/src/win/approved_connections.rs) 先持久化该设备的单独授权，再签发凭据。以后用已授权设备 ID 和专用 PSK 建立会话，宿主可逐项撤销。手填配对码仍是既有入口。见 [本机凭据](local-credentials.md)。
- [Windows Tailnet 桥](../windows/app/src/win/tailnet.rs) 可同时运行官方 Tailscale 与自建 Headscale。控制 TCP 与媒体 UDP 通过回环桥接，依据设备归属与实际配对连接选路。会话底栏能显示来源与 P2P／DERP。双节点与持续媒体有隔离检查记录，两个真实账号同时登录和跨网络线路表现仍待验。见 [内置 Tailscale](tailscale.md)。

## 宿主系统动作和控制端入口

`desktopActionRequest` / `desktopActionResult`（35/36）在会话内传输。除 `desktopActionsV1` 外，显示桌面、立即锁屏、重启和关机分别按 `showDesktopV1`、`lockScreenActionV1`、`restartSystemV1`、`shutDownSystemV1` 协商。Windows 宿主调用 `LockWorkStation`，重启/关机启用 `SeShutdownPrivilege` 后调用 `ExitWindowsEx` 的 `EWX_REBOOT` / `EWX_POWEROFF`，遵循正常退出流程。系统拒绝会形成错误结果。移动会话面板可发起这些操作，重启和关机会再次确认。该改动未在 Win32 或 macOS 控制端增加这三项菜单。代码路径与协议检查见 [构建与检查记录](../BUILD-AND-CHECKS.md)。

## 物理 Windows 验收

验收应分别记载 Windows 版本、CPU 架构、显卡、驱动、显示模式、包来源和连接方向。日志在 `%LOCALAPPDATA%\QuietDesk\logs\`。

1. 在物理 x64 与 ARM64 Windows 核验安装、卸载、SmartScreen、签名更新下载及失败回滚。以设备架构对应包验证升级后的重启、连接记录和 DPAPI 凭据。
2. 用开启硬件加速的真实双向会话检查 DXGI、适用的硬件 MFT 与软件回退、首帧、长时间连续滚动、CPU/GPU 占用、声音与实际帧率。在双屏混合 DPI、旋转、休眠唤醒和热插拔后验证坐标与显示器选择。
3. 逐项确认首次审批、重连与撤销，局域网与双 Tailnet 线路，UDP 被阻断时的恢复，以及远端实际锁屏、重启和关机及系统拒绝回执。
4. 检查屏幕/外设输入、IME、锁定相对鼠标和失焦释放。检查互传文件在 Finder/资源管理器一次粘贴与拒绝行为，切换蓝牙/有线声卡后的音频，以及窗口/全屏的独立光标。

最新 [构建与检查记录](../BUILD-AND-CHECKS.md) 留有 63 项 Windows 互通和两架构便携包 PE 检查。历史 Wine、Parallels 和 CI runner 的结果应按各自环境解读。
