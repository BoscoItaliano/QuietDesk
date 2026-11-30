# WP-24 Swift 协议核心：中继票据凭据

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-24。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/03-wire-formats.md` 的 § 12，`docs/account/06-kernel.md` 的 § 9.2 中 `relay.*` 操作，`docs/account/02-architecture.md` 的 § 6。
3. 阅读现有代码：`Sources/QuietDeskCore/RelayProtocol.swift`、`RelayTLSChannel.swift`、`RelayViewerBridge.swift`、`RelayHostRegistration.swift`、`RelayNodeCertificate.swift`、`RelayNodeProbe.swift`，以及 `AppChecks/RelayConnectionChecks.swift`、`AppChecks/RelayCertificateChecks.swift`、`scripts/run-relay-client-checks.sh`。
4. 在 `docs/account/09-work-packages.md` 确认 WP-10、WP-21 已完成。未完成则停止并说明。

## 目标

Swift 中继客户端可以用账号服务签发的票据接入平台中继，主控桥与被控登记都支持。接入码方式的行为不变。

## 范围

- `RelayMessage` 增加可选字段 `ticket`。校验规则改为：需要接入凭据的操作必须带接入码或票据之一。票据文本长度不超过 1024。
- 接入凭据类型：接入码（32 字节），或票据提供者。票据提供者是一个异步回调，每次新建到节点的连接时调用，返回当前有效的票据。主控桥、被控登记、节点探测都接受这个类型，现有以接入码为参数的入口保留。
- 被控登记：`register`、每次 `accept` 和重连都向票据提供者取票据。票据方式下仍发送 32 字节的 `ownerKey`。
- 主控桥：`connect`、`datagram` 与节点信息查询都向票据提供者取票据，包括会话中途新开的辅助通道。
- 证书信任：支持只凭叶证书 SHA-256 指纹固定（账号服务下发的是指纹而不是证书）。指纹为空时走系统信任。现有的按证书固定方式不变。
- 已鉴权的节点能力不含 `ticket` 时，票据方式立即失败并给出明确错误。节点仅返回 `unauthorized` 时，客户端提示节点可能不支持票据或票据已被拒绝，保持票据模式失败。
- 账号握手与会话在中继上的运行方式不需要新协议：握手连接和会话连接都拨向主控桥的本机端口。确认 `AccountExchange` 能在中继桥上工作并补一个检查。
- 检查：`scripts/run-relay-client-checks.sh` 增加 `--ticket` 模式，用 WP-21 的真实中继程序（票据公钥由测试生成，票据用 `account/wire` 的小工具或固定向量签发）。

## 不在范围内

- 应用层代码（WP-26、WP-27）。
- 中继限速。

## 验收

- `swift build --product QuietDesk`、`swift build --product QuietDeskChecks` 通过，`QuietDeskChecks` 全部通过。
- `./scripts/run-relay-client-checks.sh --ticket` 通过，覆盖：票据登记与接受电路；票据主控桥建立控制通道与 UDP 租约；打洞辅助在票据方式下照常工作；票据过期后新连接向提供者取到新票据并成功；目标不符的票据被拒；指纹不符时拒绝连接；节点无 `ticket` 能力时报错；账号握手经中继桥完成。
- 回归：`./scripts/run-relay-client-checks.sh` 的全部现有模式、`./scripts/run-relay-certificate-checks.sh`、`./scripts/run-relay-connection-checks.sh`、`./scripts/run-mobile-interop-checks.sh` 通过。

## 交付

1. 分支 `account/wp-24-swift-relay-ticket`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；公开接口清单与用法示例，供 WP-26、WP-27 使用。

## 后续客户端接入

WP-26 与 WP-27 使用线路计划的 `endpoint`、`deviceID` 和 `try RelayLeafPin(sha256: plan.certSHA256)`。空指纹使用系统信任。将 `RelayAccessCredential.ticket` 的异步回调传给 `RelayViewerBridge(endpoint:credential:deviceID:udpEnabled:leafPin:)`。回调每次连接都调用 `relay.viewerTicket`，保留原计划的会话 `session` 或同账号目标 `uuid`，并核对返回的节点、端点和设备与当前线路一致。应用使用 `onReady` 的本机端口建立 QDAX、控制及辅助连接，在线路取消或退出会话时调用 `stop()`。

被控端以 `relay.hostTicket` 获取登记的初始配置及 32 字节 `ownerKey`，在 `RelayHostRegistration(endpoint:credential:deviceID:ownerKey:localPort:leafPin:)` 的回调中按同一登记配置取新票据，通过 `onStatus` 上报 `relay.hostStatus`。节点、端点、设备、固定指纹或 `ownerKey` 变化时，停止旧登记并用新配置建立登记。

票据桥在 QDAX 短连接正常关闭或单条电路失败后继续监听，其他已建立的电路保持可用。`onClose` 报告整条线路终止的错误，包括发布本机端口前的能力与信任检查失败。QDAX 拨号或内层 TLS 建立失败时，应用先读取该桥的 `setupFailure` 再尝试其他线路或判断目标版本。该值记录最近一次 TCP 电路转发前的错误，在后续电路成功转发后清除。遇到此错误时按中继失败反馈或按既有规则尝试下一条线路。内层已经通过 QDAX 返回明确拒绝时，应保留被控端的拒绝原因。只有确认内层可达后才按原规则判断旧版被控端。
