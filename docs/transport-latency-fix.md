# TCP 确认策略与延迟排查

`7ea2fad` 是 0.6.5 build 14 的历史修复。症状是接收端等待完整的大视频消息时出现数百毫秒长尾，完成接收后解码通常只需几毫秒。这个修复调整了 Apple TCP ACK 策略，并给日志增加实际连接参数的读回字段。该场景后来仍有局域网长尾报告，build 15 补充了系统 TCP 传输报告。后续协议已经加入独立视频连接、DTLS UDP、发送节奏与恢复，现行通道见 [UDP / TCP 媒体](udp-tcp-transport.md)。

## 现行策略

| 位置 | 参数与语义 |
| --- | --- |
| Swift 通用 TLS 参数 | `SecureTransport.parameters(..., responsiveAcknowledgements:)` 缺省为 `false`。TCP 始终设置 `noDelay`，根据参数设置 `NWProtocolTCP.Options.disableAckStretching`。 |
| macOS 桌面连接 | Viewer 的桌面拨号显式启用该选项，Host 用 `MediaSecureTransport.tlsParameters` 创建监听器，该工厂默认开启，接收连接继承监听设置。视频/bulk 的角色工厂也默认开启。映射专用参数走 background，关闭此选项。 |
| iOS、Windows 与 Android | iOS 桌面拨号与辅助连接通过 `MediaSecureTransport.tlsParameters` 使用默认启用的策略。Windows 和 Android 的 Rust 桌面 TLS 设置 `TCP_NODELAY`，ACK 时序由对应的操作系统 TCP 栈处理。 |
| 应用层流控 | 旧 Wire 的 `acknowledgement`、新版 `mediaFeedback` 的重组/解码确认用于释放帧信用或请求恢复。它们与系统 TCP ACK 处在不同层。UDP 媒体由 DTLS 数据报及有界反馈控制。 |

关闭 ACK stretching 属于单个连接的系统配置，允许更及时的 ACK（Apple SDK 描述为每两个数据包确认），和每包立即确认有不同语义。新旧设置可以使用相同 TLS 和 Wire 格式。macOS 的 `connectionReady` 针对可读到的直连参数记录 `tcpAckStretchingDisabled`，1 为开、0 为关。中继连接记录 `relayControl`，因为本地回环 TCP 参数并不能代表中继外层的真正远端套接字。配置读回和抓包观察到的确认时序是两类证据。源码见 [Transport.swift](../Sources/QuietDeskCore/Transport.swift)、[MediaSecureTransport.swift](../Sources/QuietDeskCore/MediaSecureTransport.swift)、[macOS 会话](../Sources/QuietDesk/DeskModel.swift) 和 [Rust TLS](../windows/core/src/tls.rs)。

## 历史结果与现在如何复测

- 当时的 134 项核心检查包含双端启用、两个混合方向和默认参数读回。回环 TLS 验证了约 256–280 KiB 的合成视频、二进制消息和应用确认的顺序。Universal 和 ad-hoc 签名构建亦通过。历史结果证明了配置与兼容，真实无线链路的 ACK 数量和延迟改善没有由该次回环量出。
- 当时对合成大报文分段写入的实验确认，TCP 接收仍要等齐同一消息。后续独立视频/bulk、限速提交和 UDP 将这个问题拆到不同通道。局域网突发的当前机制见 [局域网视频突发](lan-video-bursts.md)。
- 对照两种路径时固定两端版本、画质、内容和显示设置，开启并导出台式应用的性能日志。对比视频 `receiveBody`、`videoAck`、发送积压、TCP 重传/乱序字段、实际帧率与路由。需要重现历史 TCP 情况时在下一次连接选择仅 TCP，并记录使用独立视频还是兼容流。若要证明 ACK 行为或端到端改善，另采实际链路与屏幕响应数据。

脚本与字段见 [性能诊断](performance-diagnostics.md)，整体构建与测试证据见 [构建与检查记录](../BUILD-AND-CHECKS.md)。
