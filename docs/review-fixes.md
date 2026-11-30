# 历史代码审查修复归档

该审查以 `1cb8a23` 为基线，修复从合入剪贴板修正的 `5d364d8` 起步。原始归档提交为 `c12d75e`。下表保留当时的问题编号和相应的修复，用于定位历史变更。现行媒体、凭据和本机权限按链接中的最新实现阅读。

## 修复记录

| 原编号 | 当时的修复 | 提交与源码 |
| --- | --- | --- |
| 1、2 | 将正常编码丢帧与真实失败分开，归还信用并按需请求关键帧。旧视频路径当时引入最多三帧的有界流水线与逐帧 ACK。显示端丢旧/重复帧仍保留解码确认。 | `8274720`、`f35ae40`、`e350162`。[Capture.swift](../Sources/QuietDesk/Capture.swift)、[RemoteCanvas.swift](../Sources/QuietDesk/RemoteCanvas.swift) |
| 3 | 兼容的剪贴板文件分块窗口。新版分块 256 KiB、最多 16 条在途，旧版维持 32 KiB 停等。累计 ACK 拒绝超前，忽略重复。 | `072bf35`。[ClipboardTransfer.swift](../Sources/QuietDeskCore/ClipboardTransfer.swift) |
| 4 | 把视频解析、解码确认和文件数据处理移到会话数据队列，保留控制消息的有序完成屏障。使用共享视频缓冲以减少不必要复制。 | `7744fde`。[SessionDataChannel.swift](../Sources/QuietDesk/SessionDataChannel.swift)、[Transport.swift](../Sources/QuietDeskCore/Transport.swift) |
| 5 | 前向保密的可行性做过本机对照，保留了现有 PSK 套件。结论见下节。 | `c12d75e`。[安全说明](security.md) |
| 6 | 在派发到 UI 前预留并限制待认证连接，对同地址的高频握手和等待时间设上限。 | `ca2e1c8`。[HandshakeAdmissionPolicy.swift](../Sources/QuietDeskCore/HandshakeAdmissionPolicy.swift) |
| 7、8、9 | 给自动剪贴板设置应用层限额、后台准备/校验图片并以修订保护先后顺序。保留基线的剪贴板回环抑制与显式复制。复制的配对码按本机敏感内容处理，限时清理同一修订。 | `36d202f`、`b4527b8`、`cbe96e9`、`5d364d8`、`304389e`。[ClipboardSync.swift](../Sources/QuietDesk/ClipboardSync.swift)、[ClipboardPrivacy.swift](../Sources/QuietDesk/ClipboardPrivacy.swift) |
| 10、11 | 统一用包含睡眠的单调会话时钟，按已有偏好处理睡眠后的重连。保留被拒、主机或网络不可达的即时原因和重试分类。 | `40481df`、`63c9db8`。[SessionClock.swift](../Sources/QuietDeskCore/SessionClock.swift)、[Transport.swift](../Sources/QuietDeskCore/Transport.swift) |
| 12 | 文件接收前检查空间，使用实例租约识别可回收的残留临时目录，保护正常接收的数据和旧目录。 | `1bc7e3a`。[ClipboardStorage.swift](../Sources/QuietDeskCore/ClipboardStorage.swift) |
| 13、14 | 持续集成加入独立应用回归。协议解析覆盖截断、长度、越界、数据切片、乱序/重复与 TCP 半包/粘包等用例。 | `1091cd7`、`03e271a`。[CI](../.github/workflows/ci.yml)、[检查入口](development.md#检查入口) |
| 15 | 按 HostSession/ViewerSession 收拢连接资源，会话结束后替换。异步回调比对资源身份，保留恢复屏障、重连意图和 UI 绑定。 | `a93e494`。[Sessions.swift](../Sources/QuietDesk/Sessions.swift)、[SessionDataChannel.swift](../Sources/QuietDesk/SessionDataChannel.swift) |

三帧窗口是旧视频的历史修复，后续媒体有独立在途窗口、流代次、编码恢复与 UDP 分块校验。后续增补的声音、HEVC、显示器切换和移动端能力也独立落地。参见 [UDP / TCP 媒体](udp-tcp-transport.md)、[编码与画质](high-frame-rate.md) 与 [移动端实施状态](mobile-plan.md)。

## 历史 TLS 对照与现状

历史在 macOS Network.framework 用合成的 32 字节 PSK 跑本机回环。现有 TLS 1.2 / `TLS_PSK_WITH_AES_128_GCM_SHA256` 握手成功，要求 TLS 1.3 的 external PSK 对照未建连。该实验只确认当时配置与系统的行为。当前桌面 TLS 1.2 PSK 和媒体 DTLS 1.2 PSK 依旧使用纯 PSK 套件，不能从中获得前向保密。媒体临时 PSK 由已有控制 TLS 分发。首次审批新增的临时密钥交换用于签发专用凭据，随后的桌面会话仍遵循现有桌面套件。节点 TLS 和内层桌面认证是不同的协议层。参见 [桌面 TLS](../Sources/QuietDeskCore/Transport.swift)、[媒体 TLS](../Sources/QuietDeskCore/MediaSecureTransport.swift)、[首次审批](../Sources/QuietDeskCore/ConnectionApproval.swift) 与 [安全说明](security.md)。

## 历史验证口径

归档当时记录 216 项 Swift 和 8 项 Python 检查通过，最后的图片顺序修复后重跑了 Core 与剪贴板专项。环境使用合成视频、内存剪贴板、临时文件、假系统事件与本机 TLS。结果适用于当时的回归范围。它未含物理双机录屏、真实剪贴板和系统输入、权限升级、Intel/macOS 14 设备或公网吞吐验收。后续验证及各平台边界见 [构建与检查记录](../BUILD-AND-CHECKS.md)。
