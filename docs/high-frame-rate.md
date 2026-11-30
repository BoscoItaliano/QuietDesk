# 视频编码、画质与高帧率

画质选项设定分辨率、帧率和目标码率的上限。Swift 协议最高可协商原分辨率（最长边最多 8192，另限 3600 万像素）、240 fps、100 Mbps。实际画面取决于源屏幕刷新率和内容变化、两端能力、传输路径、显示节奏及当前画质策略。静止桌面可以显示约 0 fps，随后可能有少量精修帧。生效值应看会话状态或诊断，100 Mbps 是画质目标的上限，瞬时线上速率还受发送节奏和协议开销影响。线格式定义见 [Protocol.swift](../Sources/QuietDeskCore/Protocol.swift) 和 [messages.rs](../windows/core/src/messages.rs)。

## 编码和能力协商

- H.264 是默认兼容路径。Swift 对端具备 `hevcVideoV1` 时，控制端在本机 VideoToolbox 硬件 HEVC 解码可用的前提下请求 HEVC。Mac 宿主探测 Apple 芯片上的硬件 HEVC 编码，Intel 宿主使用 H.264。
- `hevc444VideoV1` 和 `chromaSubsampling` 把 HEVC Main 4:4:4 真彩形成单独选择。宿主需实际通过 4:4:4 硬件编码探测，控制端需能硬解对应参数集。4:4:4 可保留彩色文字和细线的色度，4:2:0 是兼容和计算压力下的可用档位。画质界面区分所选 4:4:4 与实际正在送出的色度。
- `higherFrameRateVideoV1` 和 `preferredHigherFrameRateSettings` 承载 60 fps 以上的档位。旧端读到兼容的基础或高刷偏好，更新端才使用扩展列表。macOS 的高速采集采用有界编码流水线，在高帧率下可以并行提交，画面等待时优先保留最新采集。在 60 fps 以上关闭 VideoToolbox 的 `RealTime` 属性，以避免部分编码器经历静止后持续限制输出帧率。真正需要恢复参考链时仍强制 IDR。
- 视频路径切换或编码尺寸变化以实际解码的关键帧提交，旧画面可以保留到候选流可用。同流仅码率热更新不需要主动出新 IDR。解码确认和上屏之间仍有队列与调度，解码帧数和肉眼看见的帧数分别取证。

实现入口为 [Video.swift](../Sources/QuietDeskCore/Video.swift)、[VideoDecoder.swift](../Sources/QuietDeskCore/VideoDecoder.swift)、[Capture.swift](../Sources/QuietDesk/Capture.swift) 和 [RemoteCanvas.swift](../Sources/QuietDesk/RemoteCanvas.swift)。

## 适应窗口和原始大小 1:1

macOS 控制端的「适应窗口」缩放本地画面。当 Mac 宿主声明 `videoViewportV1` 时，控制端还会把画布的物理像素宽高用作远端编码上限。窗口、全屏或 Retina backing scale 变化会更新视口，连续拖动结束后再去抖发送。缩放保持源画面比例，编码尺寸向下取偶数，同时遵守画质档位、最长边和总像素限制。

「原始大小 1:1」清除视口上限，宿主仍遵守所选画质、编码器和网络的约束。视口是当前会话的临时值。仅视口调整不保存为用户画质，窗口限住的像素不用于记录跨会话稳定尺寸，线路质量测速也使用自己的测量条件。协议和限制见 [媒体传输](udp-tcp-transport.md)、[RemoteCanvas.swift](../Sources/QuietDesk/RemoteCanvas.swift) 和 [LiveVideoSettings.swift](../Sources/QuietDeskCore/LiveVideoSettings.swift)。

## 弱网、算力与恢复

| 观测 | macOS 的行为 |
| --- | --- |
| 发送来不及 | 活动流的预测帧排在约 100 ms 积压之后且持续约 50 ms，宿主将编码目标暂时减半（至少 1 Mbps），保持传输的原协商节奏排空。积压低于或等于约 35 ms 持续一秒后，恢复最新协商目标。同一流内生效。 |
| 路径拥塞 | 控制端结合交付延迟、有效 RTT、丢包与实际吞吐，优先降码率。码率太低时先降低帧率以保持可读性，再缩小尺寸或进一步降帧。随机丢包是否随减载消失通过采样判断。 |
| 编解码不足 | 优先降帧率，通常保到 60 fps，开启「清晰优先」可先降到 30 fps。仍不足时，只有控制端解码是较慢一侧时才可先放弃 4:4:4，再按情况缩小画面。宿主编码较慢时直接按尺寸与帧率调整。 |
| 网络转好 | 从线路观察到的稳定码率尽早回升，随后逐档恢复帧率和像素尺寸，仍受选定上限、当前视口与编解码余量约束。持续健康且有解码帧时，低活动桌面也可逐步回到原分辨率。曾因算力降下的尺寸退避后再试，4:4:4 在足够解码余量且尺寸恢复后再试。 |
| 画面静止 | 关键帧或较大预测帧后，可在约 0.25、0.5、1、2 秒对最后画面做最多四次渐进精修。用普通预测帧重编码，按通次增加质量并暂时调节码控。恢复运动后按最新协商配置编码。新画面推迟精修，暂停、重配、恢复、等待新光标采集帧或积压刹车时停做精修。 |

控制端调参使用可选的 `adaptiveVideoV1` 和媒体 stats 的 `deliveryMilliseconds`。没有该能力时沿用对端支持的档位。macOS 在适用的非 LAN 会话中可以记住同记录、同比例的 `sustainedVideoSize` 起步值，手动重选画质可重新尝试上限。具体策略在 [MediaPathPolicy.swift](../Sources/QuietDeskCore/MediaPathPolicy.swift)，发送积压与静止精修源于 [MediaSession.swift](../Sources/QuietDeskCore/MediaSession.swift) 和 [Capture.swift](../Sources/QuietDesk/Capture.swift)。

## 各端差异

| 平台 | 编解码与可用功能 |
| --- | --- |
| macOS | ScreenCaptureKit 和 VideoToolbox，H.264 / HEVC / 条件满足时 HEVC 4:4:4。可协商 240 fps 与 100 Mbps 的画质上限，并接入视口、发送积压制动、静止画面细化与基于算力及网络的调节。Apple 芯片和 Intel 的可用编码器不同。 |
| Windows | Win32 应用以 Media Foundation H.264 为实际视频路径，DXGI 与 D3D11 可用时优先，H.264 宿主试用硬件 MFT 并可回退软件。宿主编码帧率限于 60。Rust 可解析 HEVC 和更高档位的线格式。 |
| iOS/iPadOS | Swift 控制端用 VideoToolbox 与系统显示层。能按宿主能力和本机硬解探测请求 HEVC 和 4:4:4。手机和平板的刷新率、热状态与界面可选档限制实际表现。 |
| Android | Android 控制端 `MediaCodec` 支持处理 H.264 和 HEVC 类型的码流并优先挑选硬解器，Rust Viewer 当前走兼容画质协商。宿主 `MediaProjection` 通过输入 Surface 送给 H.264 `MediaCodec`，编码帧率在 15–60 范围内。不同设备的编解码器与高刷表现需实测。 |

参见 [Windows 编码](../windows/app/src/win/codec.rs)、[iOS 会话](../ios/QuietDeskMobile/MobileViewerSession.swift)、[Android 解码](../android/app/src/main/java/local/quietdesk/mobile/session/VideoSurfaceDecoder.java) 和 [Android 编码](../android/app/src/main/java/local/quietdesk/mobile/host/ScreenSurfaceEncoder.java)。

## 证据边界

[构建与检查记录](../BUILD-AND-CHECKS.md) 保存 Apple 芯片离线合成编码、码率热更新、视口、UDP 回环积压与画质策略的验证。它们可以确认行为与协议，实际动态桌面持续 240 fps、物理两机缩窗与积压效果、macOS 14/Intel、Windows 显卡和移动设备高刷新仍需分别测量。发送峰值的历史实验见 [视频突发排查](lan-video-bursts.md)，采样方法见 [性能诊断](performance-diagnostics.md)。
