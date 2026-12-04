# 性能诊断与线路质量

macOS 可以按连接记录应用阶段计时，也可在独立测速会话中比较几条线路。阶段计时用于定位编码、排队、交付和显示环节，线路测速比较实际建连与收到的媒体。Windows 的 [`host video stats`](../windows/app/src/win/video_stats.rs) 记录在 Win32 文本日志中，下面的 Python 工具读取 macOS 导出的诊断 JSONL。移动端可查看会话、节点验活或线路状态，物理设备的画面与网络仍需单独取证。

仅需回看一次 Mac 主控连接时，打开「流量统计 → 连接记录与诊断报告」，选中记录后点「查看完整诊断报告」。本机最多保留最近 100 条，可在报告窗口导出 JSON。下方的 JSONL 性能日志适合逐阶段排查。如要提交最近一次连接的匿名摘要，使用[匿名报告导出入口](guides/desktop-tools.md#导出最近一次连接的匿名报告)。

## 采集和解析日志

1. 两端 macOS 的菜单栏 QuietDesk 菜单打开「后台与诊断偏好 → 性能诊断」。默认关闭，状态不跨进程，能够在现有会话开启。导出、切到设置等操作可能释放本地画布控制，恢复输入按原焦点规则操作。
2. 记录两端系统、硬件、路径、应用版本和画质上限/实际值。先静止约 15 秒，再用同一段内容持续复现约两分钟，记下开始、停顿与路径切换时间。静止画面间歇 0 fps 是可能的正常状态。
3. 分别选择「导出日志…」，标清 Viewer 与 Host。导出前应用会排空尚未写出的诊断时间窗口，默认文件名 `QuietDesk-logs-<时间>.txt`，内容为 JSONL。结束后可关闭计时。

从仓库根目录运行 [analyze-performance.py](../scripts/analyze-performance.py)，输入一个或多个 JSONL 或导出 TXT。下方第二条命令可验证报告解析。

```sh
python3 scripts/analyze-performance.py viewer.jsonl host.jsonl --output report.md
python3 -m unittest discover -s scripts/tests -p test_performance_report.py -v
```

省略 `--output` 会把 Markdown 写到终端。脚本对文件、角色、本地启动段、`connectionID`、指标和 `messageKind` 分组，`applicationStarted` 开新段。它跳过不合法的行并计数，缺失样本与真实零值分别显示。两端的 `connectionID` 各自分配，核对复现时间和帧序号后再对照。

## 日志字段

`performanceWindow` 的 `performance` 对象含 `metric`、`unit`、`count`、`minimum`、`maximum`、`mean`、`p95UpperBound` 和 `windowMilliseconds`，可能带 `messageKind`、`worstIdentifier`。通常每五秒聚合一次。脚本按样本数加权得近似均值，P95 列取**各窗口 P95 上界中的最大值**。关闭开关会使旧计时 token 失效。时间为微秒，脚本显示毫秒，字节显示 KiB，事件/状态用 count。

| 字段 | 范围 |
| --- | --- |
| `sendQueue` / `sendCompletion` / `pendingSendBytes` | 发送调用到开始提交的等待、首次提交至最终 `contentProcessed` 回调、尚未处理的本地字节。匀速提交也会等待，系统回调提供的是本地边界。 |
| `receiveHeaderWait` / `receiveBody` / `messageHandler` | 读 4 字节头的等待、已获长度后的读体与解析、处理器到允许再读的等待。读头包含空闲期，读体还受发送节奏和本机调度影响。 |
| `roundTrip` | 应用控制心跳往返，包含两端应用调度。 |
| `tcpSmoothedRTT` / `tcpMinimumRTT` / `tcpRTTVariance` / `tcpReportDuration` | Network.framework 的单段 TCP 传输报告所含平滑 RTT、最小 RTT、RTT 变化估计与报告时长，按微秒保存。`tcpRTTVariance` 是系统的时间估计。 |
| `tcpRetransmittedBytes` / `tcpOutOfOrderBytes` / `tcpSentBytes` / `tcpReceivedBytes` | 同一 TCP 报告区间的重传、乱序和双向字节数。结合时长和实际路径读，无法换算成精确丢包个数。可能没有可用系统报告。 |
| `captureAge` / `captureInterval` / `captureReplaced` | 新画面待编码时间、有效采集回调间隔、旧待处理画面被更新画面替换的计数。 |
| `encodeSubmit` / `encode` / `encodeCallbackQueue` / `encoderDropped` | 编码提交、提交到输出、输出回调排队，以及编码器正常丢弃的记录。编码阶段含 CoreMedia/AVCC 准备与调度。 |
| `encodedBytes` / `keyframeBytes` / `videoOutstanding` / `videoAck` | 压缩载荷、其中关键帧载荷、有界在途帧采样、从编码结果到宿主收到解码确认的等待。 |
| `decodeQueue` / `decodePrepare` / `decode` | 解码排队、组装样本/格式/解码会话到提交、提交到结果回调。 |
| `decodeToDisplay` / `displayEnqueue` / `displayReplaced` | 解码结果暂存到显示层入队、入队本身的耗时、待显示帧被替换的次数。未覆盖屏幕光学呈现。 |
| `encoderHardware` / `decoderHardware` | 查询成功时 1 为硬件、0 为软件。查询失败时没有样本。 |
| `mediaRoundTrip` / `mediaReassembly` / `mediaSwitch` / `mediaDecodeInterval` | UDP 媒体往返、接收侧的组帧等待、媒体事务切换耗时、解码帧间隔。 |
| `mediaDatagramSentBytes` / `mediaDatagramReceivedBytes` / `mediaRepairBytes` | 应用层 UDP 媒体记录发送、接收、修复字节的采样。节点、DTLS 和系统额外开销有各自口径。 |
| `mediaExpired` / `mediaRecovery` / `mediaTransport` | 到期与恢复事件，传输切换指标值 1 表示 UDP、2 表示 TCP、3 表示 shared。 |

事件、指标和单位以 [PerformanceDiagnostics.swift](../Sources/QuietDeskCore/PerformanceDiagnostics.swift)、[DiagnosticLog.swift](../Sources/QuietDesk/DiagnosticLog.swift) 和脚本为准。日志使用枚举事件、数值、可选的已校验构建标识与匿名连接/帧标识。性能窗口不记录画面内容、原始输入、剪贴板载荷或配对码。诊断启用会产生计时和写盘开销。

## macOS 线路质量实测

对已保存的设备发起线路测速，按 15、30 或 60 秒测量选定候选。它建立测量用的配对连接，收集真实媒体，而已支持 `qualityProbeV1` 的宿主可在测量期间提供动态探针画面。检测记录来自 [RouteQualityBenchmarkRunner.swift](../Sources/QuietDesk/RouteQualityBenchmarkRunner.swift) 与 [RouteQualityBenchmark.swift](../Sources/QuietDeskCore/RouteQualityBenchmark.swift)。

| 项目 | 实际字段 |
| --- | --- |
| 建连与画面 | `connectMilliseconds`、`firstFrameMilliseconds`、`measuredSeconds`、`appliedQualitySummary`、`hostSupportsQualityProbe` |
| 路径 | `finalRoute`、`finalRouteLabel`、`punchedDirect`、`fellBackToTCP`。结果结合有效媒体驻留时间及实际打洞。主动只测 TCP 的路线没有 UDP 回退样本。 |
| 应用往返 | `controlRTTMeanMilliseconds`、`controlRTTMaxMilliseconds`、`udpRTTMeanMilliseconds`、`udpRTTMaxMilliseconds` |
| 原片损失 | `udpLossMeanPercent`、`udpLossMaxPercent`、`settledFragments`、`lostFragments`。分母是已结算的 UDP 分片，修复结果和收到的应用帧率分开看。无有效 UDP 样本时不把丢片当成 0%。 |
| 流量与解码 | `averageMegabits`、`peakMegabits`、`averageFPS`、`peakFPS`、`decodedFrames`。流量按会话观测，峰值按采样窗口。 |

历史结果按设备与候选线路归属，结合多次测量评估稳定性。节点「测速验活」测节点可达性、TLS/鉴权和可用的服务信息，仅覆盖节点这一段。它无法代替配对媒体会话。

## 阅读结果与证据边界

固定画面与设置做同一路线的重复对照。视频体读取变慢时看 `sendQueue`、`pendingSendBytes`、RTT、丢片和目标码率。随后比较 `encode`、`decode` 和 `decodeToDisplay`。同一观察可能包含几段重叠时间，两端单调时钟无共同原点，不能直接相减或把摘要串接成屏幕到屏幕延迟。实际可见延迟需独立观测，例如录下输入事件和屏幕响应。

排查快速滚动或切换窗口的延迟时，固定两端显示设置、画质和动态内容，对照关键帧大小（`keyframeBytes`）、发送积压（`pendingSendBytes`）与接收侧组帧、解码时间。再用「仅使用 TCP」新建同一线路的会话，记录实际选用的独立视频或兼容控制连接，对照 `receiveBody`、`videoAck` 和 TCP 重传字节数。
