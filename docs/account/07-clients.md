# 07 四端接入设计

[返回索引](README.md) · [架构](02-architecture.md) · [线格式](03-wire-formats.md) · [内核](06-kernel.md)

本文说明账号功能在两套协议核心和四个应用里的落点。文件名是建议，实施时可按现有代码风格调整，但职责划分和对外行为不变。所有"现有"文件路径均已对照基线提交核实。

## 1. 四端共同规则

**内核宿主**

- 每个应用有一个内核宿主对象：启动与停止账号内核，发送桥接请求，按 `rev` 轮询状态快照并发布给界面。
- 启动时机：本机已保存服务器地址、已登录，或用户打开账号页面时。此前不启动。
- 桌面端内核进程异常退出时自动重启，最多每 5 秒一次，并重新发送 `account.start` 与 `account.host.set`。
- 应用退出时先停止内核。

**存储密钥**

首次启动内核时生成 32 个随机字节，存入各平台现有的安全存储，之后每次启动原样传入。

| 平台 | 位置 |
| --- | --- |
| macOS | `KeyStore.saveSecret`（`Credentials/session-secrets.json`），条目名 `account.kernel.storage` |
| Windows | `settings.json` 的新字段，DPAPI 保护，做法与现有配对码相同 |
| iOS | 应用 Keychain 的 generic password，服务名 `local.quietdesk.mobile.account`，`AfterFirstUnlockThisDeviceOnly` |
| Android | `SecureCredentialStore` 的新键，由现有 AndroidKeyStore 密钥加密 |

存储密钥读不出来时（例如 iOS 重签后钥匙串不可读），生成新密钥。内核会把旧状态文件改名保留并按未登录启动。

**内核状态目录**

| 平台 | 目录 |
| --- | --- |
| macOS | `~/Library/Application Support/<AppDataLocation.folderName()>/Account/` |
| Windows | `%LOCALAPPDATA%\QuietDesk\Account\` |
| iOS | 应用容器 `Application Support/QuietDeskMobile/Account/` |
| Android | 应用私有目录 `files/account/` |

**主控端：线路执行器**

对 `qd:` 目标的每次连接：

1. 调用 `account.routes` 取线路计划。失败时显示内核给出的 `message`。
2. 依次尝试计划里的线路。`lan` 直接拨号，超时 1.5 秒。`line` 先调用 `account.line.open` 得到回环端口再拨号。`relay` 用现有的中继桥（阶段二）。
3. 在连接上执行握手搬运。收到第一帧之前失败的换下一条线路。
4. 握手得到凭据后，用同一条线路按受信任凭据通道建立控制连接，随后与普通会话相同。
5. 会话结束后关闭 `account.line.open` 打开的端口，并调用 `account.session.report`。
6. 自动重连先复用内存里的凭据，被拒绝时重新执行握手。

**被控端：握手与会话凭据表**

1. 共享监听收到 `QDPX\x01` 前缀的连接后，调用 `qdax.host.start`，按 [03 § 9.1](03-wire-formats.md#91-传输与分帧) 搬运帧。
2. 内核返回 `decision` 时：`action` 为 `approve` 直接放行，为 `confirm` 弹出确认面板，60 秒无操作视为拒绝。
3. 放行时生成凭据 ID 与 32 字节密钥，连同作用域、到期时间、对端设备 UUID 登记到内存会话凭据表，再调用 `qdax.host.finish`。
4. 受信任凭据通道的查找顺序：会话凭据表，然后是现有的已信任设备存储。
5. 快照的 `revoked` 出现新设备、本机退出登录、关闭「允许本账号设备直接连接」时，删除相关凭据并断开它们名下的连接。
6. 被控端在共享状态、端口、UDP 可用性或本机地址变化时调用 `account.host.set`。

**握手连接的并发与限流**

握手连接沿用现有的入站握手准入限制（每来源地址 10 秒内 3 次、同时 4 个待定）。握手不占用控制会话的名额。

**`qd:` 记录**

- 「我的设备」直接来自状态快照，不写入连接记录。
- 用户手动输入设备 ID 连接时，地址保存为 `qd:<设备 ID>`。这类记录不显示端口与配对码输入框。
- 现有记录的设备标识与某台账号设备一致时，在「我的设备」里合并显示，原记录保留。

**界面原则**

- 状态文字直接使用内核给出的 `message` 与 `status`，不自行推断。
- 未登录时不显示「我的设备」分区，只在账号入口显示登录引导。
- 所有账号界面在内核不可用时显示原因和重试入口，不显示空白。

## 2. Swift 协议核心（`Sources/QuietDeskCore`）

| 文件 | 内容 |
| --- | --- |
| `AccountAddress.swift`（新） | `qd:` 地址的解析、规范化、显示。供 macOS 与 iOS 共用 |
| `AccountKernelBridge.swift`（新） | 协议 `AccountKernelBridge`：以 JSON 字节收发桥接请求。握手、线路计划、凭据的 `Codable` 类型 |
| `AccountExchange.swift`（新） | 握手搬运。主控：在给定连接上完成握手并返回凭据或失败原因。被控：在给定连接上服务一次握手，把 `decision` 交给调用方决定 |
| `Protocol.swift` | `PairingKey` 增加凭据作用域。`approvedConnectionID` 为空的手动配对码不受影响 |
| `ConnectionApproval.swift` | `ApprovedConnectionCredential` 增加作用域，默认 `desktop` |
| `ApprovalTransportFramer.swift` | 新增 `QDPX` 路由。`QDPT` 路由的查找回调返回密钥与作用域，`full` 作用域按 [03 § 10](03-wire-formats.md#10-会话凭据与作用域) 放开端口映射与文件通道 |
| `MediaSecureTransport.swift`、`Transport.swift` | `full` 作用域的凭据可用于端口映射与文件通道，这两类通道也先发凭据前缀 |

要点：

- 现有三条入口路由的字节行为不得改变。建议做法是：成帧器遇到 `QDPX\x01` 时不消费前缀、不安装 TLS，直接放行；`Peer.onUnsecuredReady` 的处理方读第一个字节，`0x00` 是 8 位数字审批的首帧长度，`0x51` 是账号握手。
- `MediaSecureTransport.tlsParameters` 现在对已信任设备凭据的端口映射与文件角色直接抛错。改为按作用域判断，`desktop` 的行为与错误文案不变。
- `ConnectionApproval.authenticatedKey(on:)` 对端口映射与文件角色返回空的现有语义不变。被控端用"连接是否经 `full` 作用域的凭据前缀进入"来放行这两类通道。
- 检查放在 `Checks/` 与 `AppChecks/AccountExchangeChecks.swift`，由 `scripts/run-account-exchange-checks.sh` 运行。握手搬运用返回固定字节的假内核桥测试，不依赖 Go。

## 3. macOS（`Sources/QuietDesk`）

| 文件 | 内容 |
| --- | --- |
| `AccountKernelProcess.swift`（新） | 启动 `Contents/Helpers/QuietDeskTailnet --account`，JSON 行收发，按 `id` 匹配，异常重启。实现 `AccountKernelBridge`。做法参照 `EmbeddedTailnet.swift` 里的 `TailnetNode` |
| `AccountModel.swift`（新） | `ObservableObject`。持有快照，提供登录、设备管理、设置等方法。由 `DeskServices` 持有 |
| `AccountView.swift`（新） | 账号页面：登录引导、账号信息、设备管理、添加设备、通知 |
| `AccountCredentialTable.swift`（新） | 被控端内存会话凭据表 |
| `AccountRouteRunner.swift`（新） | 主控端线路执行器 |
| `DeskTheme.swift` | `DeskWorkspaceSection` 增加 `account`，标题「账号」 |
| `DeskModels.swift` | `DeskServices` 增加账号模型。共享端口变化时同时通知内置组网与账号内核 |
| `DeskModel.swift` | `formTarget` 及各 `prepare…Launch` 识别 `qd:` 目标；监听的凭据查找合并会话凭据表；无手动配对码时的监听；`onUnsecuredReady` 分流账号握手 |
| `ConnectionView.swift` | 「全部设备」顶部的「我的设备」分区 |
| `SharingView.swift` | 「允许本账号设备直接连接」「每次连接仍需本机确认」。阶段二增加设备 ID 与验证码卡片 |
| `WorkspaceHubViews.swift` | 「网络与线路」增加「账号线路」卡片，显示每条线路的状态、地址与开关 |

**账号页面**

未登录：

- 服务器地址（已内置默认地址时折叠显示）。证书需要固定时显示指纹和「我已核对，信任此服务器」。
- 三个入口：「账号密码登录」、「粘贴登录链接」、「用设备码登录」。设备码入口显示 8 位码与剩余时间，并提示"在已登录的设备或网页上输入此码"。
- 「注册账号」「忘记密码」用系统浏览器打开 `webURL` 下的对应页面。服务端关闭注册时不显示注册入口。

已登录：

- 账号名、本机设备名、设备 ID（可复制）。
- 设备列表：名称、平台、状态、最后在线时间。可改名、移除。
- 「添加设备」：显示登录链接二维码（用现有 `ConnectionQRCode` 生成）与有效期；输入设备码并确认，确认前显示对方的设备名、平台和来源地址。
- 「网页管理」「退出登录」。退出前说明影响：本机将从账号移除，账号线路停用，手动配对与记录不受影响。

**主控**

- 「我的设备」每行显示名称、平台图标、状态。只有 `connectable` 可点。其他状态显示原因：未开启共享、离线及最后在线时间、对端需升级、仅主控设备。
- 连接 `qd:` 目标时由线路执行器完成握手，得到的凭据以 `full` 作用域进入现有会话流程。会话状态栏显示实际线路：局域网直连、公共网络、个人线路或平台中继，以及可取得的 P2P 或 DERP 信息。
- 文件传输与端口映射对 `full` 作用域的会话直接可用，不再要求输入配对码。`fileTransferTarget`、`portMappingPairingKey` 等以"手动配对码或 `full` 作用域凭据"为条件。
- 流量统计沿用现有口径：局域网按对端地址，线路与中继按本机转接地址。

**被控**

- 已登录且未保存手动配对码时允许开启共享。此时监听使用仅存于内存、从不显示的随机密钥占位，手动配对入口保持「待配置」。未登录时行为不变。
- 同账号握手通过后不弹任何窗口。开启「每次连接仍需本机确认」时弹出确认面板，显示对方设备名与设备 ID，沿用现有 `ConnectionApprovalPanel` 的样式，但没有 8 位数字。
- 会话进行中的现有指示与「断开控制端」不变。

**预览与检查**

- GUI 走查用独立 bundle ID 的预览构建，账号数据用标注为合成的假内核桥。
- `scripts/run-account-app-checks.sh` 用真实内核进程和临时目录里的真实账号服务，覆盖登录、目录、同账号握手、撤销后断开。

## 4. iOS / iPadOS（`ios/QuietDeskMobile`）

| 文件 | 内容 |
| --- | --- |
| `MobileAccountManager.swift`（新） | 通过 `qd_account_*` 调用进程内内核，实现 `AccountKernelBridge`。前后台切换时调用 `account.setForeground` |
| `MobileAccountViews.swift`（新） | 账号页面与「我的设备」分区 |
| `ios/QuietDeskTailnet/QuietDeskTailnet.h` | 声明 `qd_account_start`、`qd_account_request`、`qd_account_stop` |
| `MobileConnectionViews.swift` | 首页置顶「我的设备」；「设置」增加「账号」；扫码入口先识别登录链接 |
| `MobileViewerSession.swift` | `qd:` 目标走线路执行器与握手。已信任凭据的现有流程不变 |
| `MobileCredentialStore.swift` | 存储密钥的读写 |
| `MobilePortMappingManager.swift` | `full` 作用域凭据可用于端口映射 |

- 登录首选「扫码登录」：复用 `MobileQRScannerView`，扫到 `quietdesk://enroll?` 链接后显示服务器地址并确认，随后调用 `account.login.link`。同时提供账号密码登录与设备码登录。
- iOS 只作主控，能力标记不含 `host`，不调用 `account.host.set`。
- 应用进入后台时内核暂停线路与轮询，回到前台后恢复并立即同步。
- 线路节点与现有两个手动节点共享同一个 Go 运行时。内存软上限沿用现有的 64 MiB 设置。
- `scripts/run-mobile-interop-checks.sh` 增加账号场景：真实内核动态库、真实账号服务、macOS 核心作被控。

## 5. Rust 协议核心（`windows/core`）

| 文件 | 内容 |
| --- | --- |
| `src/account.rs`（新） | `qd:` 地址；`AccountBridge` 特征（同步的 JSON 请求）；线路计划与凭据类型 |
| `src/account_exchange.rs`（新） | 握手搬运的主控与被控两侧，接受任意 `AsyncRead + AsyncWrite` 流 |
| `src/pairing_approval.rs` | `Incoming` 增加 `Exchange`。`classify` 识别 `QDPX\x01` |
| `src/tls.rs` | 凭据作用域。主控侧新增带凭据前缀的端口映射连接。`Acceptor::new_trusted` 的角色集合不变 |
| `src/lib.rs` | 导出新模块 |

- Rust hosts accept the file and mapping ALPNs only on live `full` account grants. A file session stays within the host's configured receive directory. Each mapping requires local approval of its exact private or loopback IP address and port. Revocation or sharing stop closes the corresponding channels and leases.
- 主控侧的端口映射（供 Android 使用）支持 `full` 作用域凭据：先发凭据前缀，PSK 按 [03 § 10](03-wire-formats.md#10-会话凭据与作用域) 派生。
- 测试：单元测试覆盖分帧与路由；`windows/core/tests/loopback.rs` 增加握手搬运回环；`scripts/run-windows-interop-checks.sh` 增加 Swift 与 Rust 双向的握手搬运和 `full` 作用域通道互通。

## 6. Windows（`windows/app`）

| 文件 | 内容 |
| --- | --- |
| `src/win/account.rs`（新） | 内核宿主：以 `--account` 启动内嵌辅助程序，状态轮询线程，实现 `AccountBridge` |
| `src/win/account_ui.rs`（新） | 账号页面与「我的设备」 |
| `src/win/tailnet.rs` | 把辅助程序的释放与启动抽成可带参数的公共函数 |
| `src/win/app.rs` | `open_host_connection` 处理 `Incoming::Exchange`；会话凭据表；主控端线路执行器 |
| `src/win/workspace.rs`、`ui.rs` | 侧栏增加「账号」；「全部设备」增加「我的设备」；「本机共享」增加账号直连开关 |
| `src/win/settings.rs` | 存储密钥字段；`qd:` 记录 |
| `src/bin/wincheck.rs` | 账号相关的 Win32 检查 |

- 辅助程序以内嵌字节在运行时释放为 `QuietDeskTailnet-<UUID>.exe`。账号模式另起一个实例，状态目录为 `Account`。
- Windows 被控端已有 8 位数字审批与已授权设备存储（`approved_connections.rs`）。会话凭据表与它并列，查找时先查会话凭据表。
- 未设置配对码时的共享规则与 macOS 相同。
- 账号线路仍由内核生成平台票据路由。Windows 的「网络与线路 → 账号中继」另提供同步自托管节点的列表、测速和本机登记开关，「新建连接 → 账号中继」显式选择节点并用被控端 UUID 和配对码连接。被控登记默认关闭，开启共享并有本机配对码后才登记。
- 同步节点的接入码只在登录时的内核快照和活动中继任务中使用。设备记录保存账号及服务绑定、节点 ID、被控设备 UUID 和既有 DPAPI 保护的桌面配对码。退出账号、删除节点或接入信息变化时，撤回对应登记及活动线路。同步自托管中继的私有转发入口只接受传统配对 TLS，账号握手及账号凭据继续使用原有入口。

## 7. Android（`android/`）

| 文件 | 内容 |
| --- | --- |
| `rust-jni/src/account_bridge.rs`（新） | 用 `dlsym` 取得 `qd_account_*`，实现 `AccountBridge`。做法参照 `tailnet_bridge.rs` |
| `rust-jni/src/lib.rs` | 导出 `accountCommand`；主控启动配置支持 `qd:` 目标，由 Rust 完成线路执行与握手 |
| `rust-jni/src/host_bridge.rs` | 被控处理 `Incoming::Exchange` 与会话凭据表 |
| `app/.../core/NativeBridge.java` | `accountCommand(String)` |
| `app/.../account/AccountManager.java`（新） | 内核宿主：启动、轮询、前后台 |
| `app/.../account/AccountActivity.java`（新） | 账号页面 |
| `app/.../MainActivity.java` | 「设备」页顶部的「我的设备」；「设置」的「账号」入口 |
| `app/.../qr/QrScannerActivity.java` | 先识别登录链接 |
| `app/.../session/SessionActivity.java` | `qd:` 目标的启动参数与状态显示 |
| `app/.../host/HostSharingActivity.java`、`HostCaptureService.java` | 账号直连开关；`account.host.set` |
| `app/.../storage/SecureCredentialStore.java` | 存储密钥 |

- 握手与线路执行在 Rust 中直接调用内核。设备 ID 被控端在本机明确选择信任后，等内核最终接受 `qdax.host.finish`，再通过 `SecureCredentialStore` 把桌面权限凭据存到 AndroidKeyStore 保护的私有存储。凭据绑定服务器、被控账号和注册的设备 UUID。后续连接须由内核认领对应主控设备及账号的新会话。
- 「ID 连接设置 → 管理受信任的设备」只显示当前安装和账号的记录。撤销会关闭使用该凭据的活动连接。
- Android 被控端每次共享仍需现场确认屏幕采集，所以在目录里只有共享进行中才是 `connectable`。
- 被控端沿用现有的前台服务。前台服务运行期间内核保持前台状态。

## 8. 界面文案

以下文案四端一致。其余文案按现有界面风格撰写。

The signed-out account screen shows “邮件服务未配置，无法发送验证码或重置邮件。” when the reachable server explicitly reports `features.mailConfigured: false`. A server that omits this optional field retains the existing account screen behavior.

| 场景 | 文案 |
| --- | --- |
| 登录时的直连说明 | 登录后，本账号的其他设备可以直接远程此设备，无需配对码。此设备需已开启共享。 |
| 设备状态 | 可连接 / 未开启共享 / 离线 · 最后在线 {时间} / 对端需升级 / 仅主控设备 |
| 无可用线路 | 无法连接「{设备名}」：{内核给出的原因} |
| 对端不支持 | 对端版本不支持账号直连，请升级对端或改用配对码连接。 |
| 账号服务不可达 | 无法连接账号服务，已登录的设备仍可互连。 |
| 被移出账号 | 此设备已被移出账号，需要重新登录。 |
| 退出登录确认 | 退出后，此设备将从账号中移除，账号线路停用。手动配对的连接和记录不受影响。 |
| 证书指纹确认 | 此服务器使用自签证书。请向管理员核对指纹后再信任：{指纹} |
| 公共网络容量已满 | 公共网络容量已满，其余线路不受影响。 |
| 同账号确认面板 | 「{设备名}」（{设备 ID}）请求连接此设备。它与此设备登录了同一账号。 |
| 未设置配对码的共享 | 仅本账号设备和已信任设备可以连接。如需让其他设备用配对码连接，请先设置配对码。 |
| 验证码确认面板（阶段二） | 「{设备名}」（账号 {账号名}，设备 ID {设备 ID}）请求远程此设备。验证码已核对正确。 |
| 验证码错误（阶段二） | 验证码不正确，请向对方确认后重试。 |
| 对方已锁定（阶段二） | 对方因多次验证失败已暂时锁定，请在 {时间} 后重试。 |

### 阶段四的被控端名单与最低策略

macOS、Windows 和 Android 的设备 ID 设置提供名单模式、黑名单及白名单，支持查看、输入设备 ID 或账号 ID、从最近来访选择和删除。禁用选项按内核的限制条目置灰并显示原因，固定密码输入提示使用内核给出的最短长度。名单和策略状态只读取内核快照及操作结果。

验证码确认面板和最近来访提供「加入黑名单」与「举报」。加入黑名单引用内核给出的已验证来访。举报先选择原因，再明确确认，同样引用来访会话 ID。控制方与 iOS 不增加入口。同账号确认面板仍沿用原有操作。

## 9. 检查脚本

| 脚本 | 创建于 | 内容 |
| --- | --- | --- |
| `scripts/run-account-go-checks.sh` | WP-01 | `account/`、`server/` 的 `go vet` 与测试。后续工作包把新增的 Go 测试并入 |
| `scripts/run-account-headscale-checks.sh` | WP-05 | 对真实 Headscale 的集成检查。WP-09 增加连通与隔离，WP-22 增加临时互通授权 |
| `scripts/run-account-exchange-checks.sh` | WP-10 | Swift 核心的握手搬运、入口路由、凭据作用域 |
| `scripts/run-account-app-checks.sh` | WP-11 | macOS 应用层：真实内核与真实账号服务 |
| `scripts/run-account-interop-checks.sh` | WP-20 | Swift 与 Rust 两套核心经真实内核的端到端互通 |
| `scripts/build-server.sh`、`scripts/check-server-docker.py` | WP-19 | 账号服务的构建与部署检查 |

现有脚本的扩展：`scripts/run-all-checks.sh` 并入 `run-account-go-checks.sh` 与 `run-account-exchange-checks.sh`；`scripts/run-mobile-interop-checks.sh` 与 `scripts/run-windows-interop-checks.sh` 增加账号场景；`scripts/build-tailnet-mobile.sh` 的源码指纹要包含 `account/` 和 `tailnet/` 下新增的 Go 文件，否则会复用过期的库。
