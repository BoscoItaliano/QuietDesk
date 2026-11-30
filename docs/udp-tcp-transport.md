# UDP / TCP 媒体传输与端口映射

QuietDesk 先建立经 PSK 认证的可靠 TCP 控制通道。两端声明 `mediaTransportV1` 后，视频能独立使用 DTLS UDP、独立 TLS TCP 或控制连接内的兼容通道。传输路径、画质上限和实际编解码能力分别协商。界面的「仅使用 TCP」关闭本次连接的 UDP 探测，仍允许协商独立 TCP 媒体。连接入口见 [使用指南](usage.md) 和 [移动端使用指南](mobile.md)。

## 通道与认证

| 流量 | 通道与语义 |
| --- | --- |
| 控制 | TLS 1.2 PSK，使用 `TLS_PSK_WITH_AES_128_GCM_SHA256`。承载 Hello、心跳、设置、按键、鼠标按下/抬起、权限、暂停与恢复控制。认证密钥来自配对码，或首次审批后签发的专属设备凭据。 |
| UDP 媒体 | DTLS 1.2 PSK，同一 AEAD 套件。会话临时媒体 PSK 由宿主在控制 TLS 中传递。视频分片、补传、FEC 及已协商的实时音频、光标位置和指针增量可走 UDP。 |
| TCP 媒体 | `quietdesk-media/1` 独立 TLS 连接。视频仍使用媒体帧封装。辅助连接须校验角色、会话 ID 和短期绑定令牌。独立连接不可用时用控制 TCP 内的 `shared` 路径。 |
| 文件与剪贴板 | 可优先使用 `quietdesk-bulk/1` 独立 TLS。失败时可回到控制 TCP。文件仍由可靠消息传输，保留接收确认和取消。 |
| 端口映射 | `quietdesk-mapping/1` 独立 TLS，不复用桌面控制连接。映射端授权、流接入与 EOF 有独立消息。 |

ALPN 控制角色为 `quietdesk-control/1`，旧对端也可按原有无 ALPN 控制路径连接。缺少 `mediaTransportV1` 时使用旧 `video` / `acknowledgement` 消息。媒体 PSK 不持久化，其分发依赖现有控制套件。认证失败或媒体回退都不会改用明文。详见 [安全说明](security.md)、[Swift 安全传输](../Sources/QuietDeskCore/MediaSecureTransport.swift) 和 [Rust TLS](../windows/core/src/tls.rs)。

## 路径确认、补传与纠错

1. 控制端和宿主交换 `MediaControl` 的 `request` / `offer`。可建立独立媒体 TCP 与经会话 PSK 认证的 UDP，验证 UDP 双向可达。控制、视频和文件可共用服务端口号，TCP 与 UDP 分别监听。
2. 协调器以 `prepare`、`ready`、`decodedReady`、`commit`、`committed` 提交候选流。媒体头带会话 ID、传输代次、编码代次、帧 ID 和关键帧标志。候选 IDR 被真实解码并提交后才切换展示路径，旧画面可保留到提交。旧代次或过期反馈不能释放新流信用。
3. UDP 重组对分片索引、数量、帧大小、时间、缓存和在途信用设限。原片缺失时按 NACK 补传，接收端先确认重组，再确认解码。参考链无法恢复时申请新 IDR。速率限制、接收信用与解码回执同时作用，静止或有界丢弃的帧不会无限积排。
4. 已协商 `fastRecovery` 时，同路径恢复可用简化事务和 UDP 控制副本，并等这次恢复的保活探测得到回复再发送 UDP 关键帧。初次开流、换路径和旧端使用完整事务。UDP 探测失败或播放反复中断时可回可靠视频，再按实现的退避重探 UDP。Swift 将候选关键帧失败与播放期间的交付失败分开计数，后者在 10 秒内达三次会要求 TCP。Rust 有独立的候选和播放重试状态。编码失败、解码变慢和静止画面应按各自证据分析。

`dynamicFrameWindow` 协商成功时，编码中与等待对端确认的帧占用同一组信用。Swift 与 Rust 可根据帧率和有效 RTT 增减窗口，最大 24 帧。未协商动态窗口时适用 `receiveFrameWindow` 或旧的三帧预算，另有编码字节上限。实现见 [Swift 重组限制](../Sources/QuietDeskCore/MediaReassembly.swift) 和 [Rust 帧窗口](../windows/core/src/media/window.rs)。

当前 FEC 按 `blockFEC` 能力协商，用 GF(256) 上 Cauchy Reed–Solomon 系统码保护原分片。每块最多 10 个原片和 3 个校验片。新版接收端可以用 `fecFragmentLimit` 把可保护的整帧上限声明为 4096 片，缺字段按 256 片。接收端校验分块布局和当前流代次，足够的独立校验片可补回缺片。校验不足仍走有界补传。只协商 `parityFEC` 的旧实现可在小预测帧用单组 XOR，缺少两种能力时走原片补传。

冗余量参考近期缺片、RTT、帧率、单帧大小和待发数据。近期缺片可把每块提升到 2–3 个校验片，关键帧最多 2 个。低丢包时主要保护 IDR 或预算允许的高帧率/较长 RTT 的预测帧。短积压可减一档，过大积压会抑制冗余。Swift 与 Rust 各自计算预算，双方交换的是实际发送的可验证分块。Swift 在近期有丢包时可约 4 ms 后重复单片小帧，避免整张小帧完全丢失后接收侧无从发出 NACK。发送节奏与恢复优先级见 [视频突发排查](lan-video-bursts.md)。实现见 [Swift 会话](../Sources/QuietDeskCore/MediaSession.swift)、[Swift 重组](../Sources/QuietDeskCore/MediaReassembly.swift)、[Rust 数据报队列](../windows/core/src/datagram_frames.rs) 与 [Rust FEC 策略](../windows/core/src/datagram_frames/fec_policy.rs)。

## 编码负载和画布上限

macOS 宿主发现预测帧已排在至少约 100 ms 的估算发送积压之后，并且压力持续约 50 ms，会暂时把运行中编码器的目标减半（最低 1 Mbps）。传输节奏仍按协商目标排空。估算积压连续约一秒在 35 ms 以内后，恢复最新协商目标。该刹车无需换流，适用于 Swift 宿主当前 UDP 和 TCP 发送路径。Rust 的有界发送队列、编码信用和控制端自适应属于各自策略。

macOS 控制端在「适应窗口」模式使用实际 backing pixels 向声明 `videoViewportV1` 的 Mac 宿主下发可选 `StreamSettingsRequest.viewport`。它和选定的画质共同限制编码尺寸，保持宿主宽高比。「原始大小 1:1」清除该视口上限。它不改动已保存的画质上限，线路测速不应用这个视口。编码格式、高帧率和弱网恢复见 [编码与画质](high-frame-rate.md)。

## 音频

经 `remoteAudioV1` 和音频请求/结果协商后，宿主按 epoch 发送 48 kHz 双声道 Opus，每个音频包 960 个采样帧（20 ms）。支持并协商互动 UDP 时优先用 DTLS，TCP 路径可保留同一音频会话的有效流。音量控制、暂停、关闭及音频代次变化会协同清理缓冲，TCP 的音频发送也受队列上限约束。

`redundantOpus` 是音频请求和响应的可选字段。双方同意且长度预算允许时，当前包可附带紧邻的上一包 Opus 载荷。播放端可用它补前一个孤立缺口，并处理乱序、有限等待和更长缺口的平滑。视频 RS 和音频包冗余分别计算。Swift 与 Rust 定义见 [RemoteAudio.swift](../Sources/QuietDeskCore/RemoteAudio.swift) 和 [audio.rs](../windows/core/src/audio.rs)。

## 映射的授权和优先级

映射以手动配对码为基础。PSK 是以配对密钥对 `quietdesk-mapping-v1` 做 HMAC-SHA256 的结果，PSK identity 同为该字符串。35/36 等桌面动作依然走桌面通道，映射仅使用消息 43–45（`mappingControl`、`mappingData`、`mappingEOF`）。macOS 宿主在本机确认允许的目标、签发临时规则并校验每条附着流。目标限于回环、私有 IPv4 或 IPv6 ULA 字面地址及合法端口。映射控制端只在本机回环监听。首连审批生成的专用桌面凭据与映射配对码是彼此独立的入口。

Swift 映射连接标为 background，有活动桌面时每方向在多条映射流间共享速率，并把读取块从 16 KiB 改为 4 KiB 以便交错发送。正常上限为每方向 256 KiB/s，视频交付延迟达到 40 ms 等压力信号可降到 32 KiB/s，再按 64、128、256 KiB/s 恢复。Rust 映射控制端同样使用独立 ALPN、有界块和逐流转发，不能继承 Swift 客户端的本地限流器。远端 Mac 的授权与限流仍由宿主执行。参见 [Swift 映射](../Sources/QuietDeskCore/PortMapping.swift)、[映射宿主](../Sources/QuietDeskCore/PortMappingHost.swift) 和 [Rust 映射](../windows/core/src/port_mapping.rs)。

## 四端实现与验证

| 平台 | 当前接线 |
| --- | --- |
| macOS | Swift 控制端和宿主，ScreenCaptureKit、VideoToolbox、端口映射两端。直连、独立通道及自托管中继均可用。加密 UDP 使用交互式视频服务类别的系统调度提示。 |
| Windows | Win32 控制端和宿主使用 Rust/OpenSSL 媒体栈、H.264 Media Foundation 和 WASAPI。本机直连及内置 Tailnet 已接入。自托管中继、端口映射在共享 crate 有实现，Win32 应用仍待接线。 |
| iOS/iPadOS | Swift 控制端，复用 Network.framework 媒体、VideoToolbox 和中继桥，支持映射控制端。 |
| Android | Rust/JNI 控制端与宿主，控制端 `MediaCodec`、`AudioTrack`，宿主 H.264 `MediaProjection` 和可选系统音频，支持自托管中继两端。映射接入在控制端。 |

## 诊断与测量边界

[运行检查](development.md#检查入口) 含协议、回环、丢包和 UDP 黑洞夹具。跨端互通与 [构建与检查记录](../BUILD-AND-CHECKS.md) 给出已跑过的测试环境。物理设备的 Wi-Fi/蜂窝、跨公网 NAT、Intel/macOS 14、Windows ARM64 与移动设备持续高负载应分别取证。线路与耗时的测量方法见 [性能诊断](performance-diagnostics.md)，节点分路见 [中继协议](relay-protocol.md)。
