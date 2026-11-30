# 局域网视频突发与关键帧恢复

画面切换、快速滚动和 IDR 都可能产生比平均单帧预算大得多的码流。即使局域网空闲 RTT 很低，视频突发仍会占据共享的上行和接收队列。排查时把编码帧大小、应用发送积压、线路 RTT/丢片、解码和上屏分开核对。切换路径、回退与画质规则见 [UDP / TCP 媒体传输](udp-tcp-transport.md) 和 [编码与画质](high-frame-rate.md)。

## 目前如何限制突发

| 环节 | 行为与边界 |
| --- | --- |
| TCP 匀速提交 | Swift 与 Rust 的视频 pacer 按目标约 2.5 倍、40–200 Mbps 范围补充发送信用。信用桶容量 64 KiB，单次最多 16 KiB。只改变发送时机，完整帧依然按 TCP 字节序读取。共享 TCP 中后续控制消息仍可能等前一个有序消息结束，独立视频 TCP 可隔离这类排队。 |
| UDP 匀速提交 | DTLS 视频按数据报发送。视频队列约按目标码率 1.6 倍、至少 2 Mbps 补充信用，桶容量按速率计算并限制在 32 KiB 内。大帧连同协议头与冗余占发送预算，原片、校验片和补传遵守有界期限。 |
| 分块纠错 | 协商 `blockFEC` 时使用分块 Cauchy RS，收齐足够数据片/校验片便可恢复缺片。分块在各自原片后安排校验，接收端可在完整参考链的截止时间内申请补传。积压越重越限制冗余，近期丢包可在短积压时保留降一档的保护。 |
| 临时减码率 | Mac 宿主用已排队字节与发送节奏估算积压。预测帧在至少约 100 ms 队列后持续约 50 ms 才触发减半（最低 1 Mbps）。发送仍按原协商速率排空。积压在约 35 ms 之内持续一秒便恢复到最近协商目标。初始 IDR 或单个大帧的体积本身不会触发。 |
| 其他业务 | 文件可使用协商后的辅助 bulk 通道，Mac 映射遇到桌面压力时让出带宽。分片提交或系统内容处理完成只说明本地发送进度，接收和解码由对端单独回报。 |

源于 [VideoSendPacing.swift](../Sources/QuietDeskCore/VideoSendPacing.swift)、[MediaSession.swift](../Sources/QuietDeskCore/MediaSession.swift)、[video_pacing.rs](../windows/core/src/video_pacing.rs) 与 [datagram_frames.rs](../windows/core/src/datagram_frames.rs)。

## 关键帧和静止画面

macOS VideoToolbox 将周期关键帧间隔配置为一小时，编码器拒绝时回退到四秒。首次开流、编码器/分辨率变化、参考链丢失与媒体事务仍主动要求真实 IDR。UDP 对关键帧给更大的修复预算，Swift 缓存默认最多六轮关键帧补传、两轮预测帧补传，实际受截止时间和剩余窗口约束。关键帧或预测帧来不及恢复时重新建立参考链，持续的 UDP 播放交付失败可回 TCP。Android 宿主在编码链丢帧后等可用 IDR，避免发送依赖已经丢失参考帧的预测帧。Windows 的采集和 H.264 MFT 有自己的出帧与关键帧策略。

macOS 静止时会在满足条件的较大帧之后重编码最后画面，最多四次渐进精修。它采用预测帧和临时画质参数，停止条件包括新画面、暂停、重配、媒体恢复与积压。画质提升程度取决于内容和硬件，重编码仍需带宽。当前恢复仍以 IDR 为界。实现见 [Video.swift](../Sources/QuietDeskCore/Video.swift)、[Capture.swift](../Sources/QuietDesk/Capture.swift)、[MediaReassembly.swift](../Sources/QuietDeskCore/MediaReassembly.swift) 和 [Android Host JNI](../android/rust-jni/src/host_bridge.rs)。

## 历史离线实验

[构建与检查记录](../BUILD-AND-CHECKS.md) 的 11 月 26 日条目记录了 M2 Pro 的 VideoToolbox 离线对照（合成滚动/换画面，2560×1440 与 3840×2160，60 fps）。

- 标准硬件编码器接受短窗口 `DataRateLimits` 以及 VBR/VBV 设置，但该样本没有得到可靠的逐帧上限。2560×1440 H.264 换画面帧在 3 / 10 / 30 / 100 Mbps 的这组样本约为 131 / 172 / 244 / 296 KB。当前以平均目标、匀速发送和短时积压刹车处理这类大帧。
- 低延迟编码器实验用逐帧 QP 缩小换画面帧，并用长期参考帧（LTR）在受控丢帧后恢复了参考链。样本同时出现较低持续吞吐、输出 4:2:0 以及部分内容下更大的帧。LTR 和逐帧 QP 限量未启用。
- 在这台设备的 3840×2160 样本中，HEVC 4:4:4 与 4:2:0 的持续编码接近，硬件解码则约为 226 fps 与 380 fps。当前只在控制端解码构成瓶颈时考虑先降色度。该结果来自合成画面、单机离线编解码，不能外推为屏幕到屏幕延迟或其他设备的持续帧率。

## 复现时采什么

固定相同动态内容、两端显示设置、网络和画质，记录生效的编码格式与路径。先查 `keyframeBytes`、`encodedBytes` 和 `pendingSendBytes`，再结合 `sendQueue`、`receiveBody`、`mediaReassembly`、`mediaRecovery` 和 `decode` 对照。视频码率是画质目标，系统 TCP 重传统计和 UDP 原片损失有不同口径。可在新会话用仅 TCP 模式作配对对照，参见 [性能诊断](performance-diagnostics.md)。

协议、pacing、FEC、积压和关键帧行为有自动化或回环证据。两台物理设备在相同的局域网布线、Wi-Fi 与具体显示模式下的滚动/切窗口对照仍待补测。
