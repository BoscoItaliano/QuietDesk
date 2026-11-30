# WP-10 Swift 协议核心：握手搬运与凭据作用域

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-10。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 完整阅读 `docs/account/03-wire-formats.md` 的 § 8 至 § 11，`docs/account/07-clients.md` 的 § 1、§ 2。
3. 阅读 `docs/account/06-kernel.md` 的 § 5.3、§ 5.4，了解桥接操作的 JSON 形状。
4. 阅读现有代码：`Sources/QuietDeskCore/ApprovalTransportFramer.swift`、`ConnectionApproval.swift`、`MediaSecureTransport.swift`、`Transport.swift`、`Protocol.swift` 里的 `PairingKey`、`TailnetAddress.swift`，以及 `AppChecks/ConnectionApprovalChecks.swift` 与 `scripts/run-connection-approval-checks.sh`。
5. 本工作包只依赖规范文档，不依赖其他工作包的代码。

## 目标

Swift 协议核心支持账号握手的帧搬运、新的入口路由、会话凭据作用域和 `qd:` 地址。macOS 与 iOS 共用这些代码。不实现任何握手密码学。

## 范围

- `AccountAddress.swift`：`qd:` 地址的解析、规范化与显示（03 § 8）。
- `AccountKernelBridge.swift`：协议 `AccountKernelBridge`（异步收发一条桥接请求）；线路计划、握手结果、`decision`、凭据的 `Codable` 类型，字段与 06 § 5.3、§ 5.4 一致。二进制字段是带填充的标准 Base64。
- `AccountExchange.swift`：
  - 主控：在调用方给出的已连接 `NWConnection` 上发送前缀 `QDPX\x01`，按 03 § 9.1 分帧，在连接与内核桥之间搬运，返回凭据或带原因的失败。区分"收到 `H1` 之前失败"与"握手得出结论"，供线路执行器决定是否换线路。
  - 被控：在调用方给出的连接上服务一次握手。内核返回 `decision` 时回调调用方，由调用方给出放行（附凭据）或拒绝，再完成最后一帧。
  - 超时按 03 § 9.1 第 5 条。帧长度越界、内核桥报错时关闭连接。
- 凭据作用域：`PairingKey` 与 `ApprovedConnectionCredential` 增加作用域，默认 `desktop`。手动配对码不受影响。
- `ApprovalTransportFramer.swift`：
  - 新增 `QDPX\x01` 路由。建议做法见 07 § 2。现有三条路由的字节行为不得改变。
  - `QDPT` 路由的查找回调返回密钥与作用域。`full` 作用域按 03 § 10 的被控端规则提供端口映射与文件通道，并保持"文件 ClientHello 只拿到文件 PSK"的分离。
  - 被控端能得知一条已认证连接所用的凭据 ID 与作用域。
- `MediaSecureTransport.swift`、`Transport.swift`：`full` 作用域凭据可用于端口映射与文件角色，这两类通道同样先发凭据前缀，PSK 按 03 § 10 派生。`desktop` 作用域的现有报错与文案不变。
- 检查：`Checks/` 里的纯逻辑检查；`AppChecks/AccountExchangeChecks.swift` 与 `scripts/run-account-exchange-checks.sh`（写法参照 `run-connection-approval-checks.sh`）。握手搬运用返回固定字节的假内核桥。

## 不在范围内

- `Sources/QuietDesk` 与 `ios/` 下的任何应用代码。现有调用点只做保持编译所需的最小适配。
- 中继票据（WP-24）。
- 握手报文的生成、解析与密码学。

## 验收

- `swift build --product QuietDesk` 与 `swift build --product QuietDeskChecks` 通过，`QuietDeskChecks` 全部通过。
- `./scripts/run-account-exchange-checks.sh` 通过，至少覆盖：前缀字节与分帧边界（长度 0 与超过 8192 被拒）；四帧顺序；各超时；主控在 `H1` 前失败与握手结论的区分；被控的放行与拒绝；`full` 凭据的控制、视频、批量、端口映射、文件五种通道可建立；`desktop` 凭据的端口映射与文件通道被拒；未知凭据 ID 被拒；文件 ClientHello 拿不到桌面 PSK。
- 现有检查不受影响：`./scripts/run-connection-approval-checks.sh`、`./scripts/run-port-mapping-checks.sh`、`./scripts/run-file-transfer-checks.sh`、`./scripts/run-media-transport-checks.sh` 通过。
- 回归：基线的三条入口路由各有一个检查证明行为未变。

## 交付

1. 分支 `account/wp-10-swift-core`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；公开接口清单与用法示例，供 WP-11 至 WP-14 使用。
