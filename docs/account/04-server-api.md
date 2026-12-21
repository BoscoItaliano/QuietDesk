# 账号服务设备 API

[账号使用指南](../account.md) · [线格式](03-wire-formats.md) · [部署与管理](../../server/README.md)

以下接口用于设备登录、目录、线路和会话。账号服务与账号内核共用请求和响应类型。组织操作另有设备签名接口。[数据类型](../../account/wire) · [组织 API](12-organizations.md#device-signed-api)

## 1. 约定

- 基础路径 `/api/v1`。请求体与响应体均为 JSON，`Content-Type: application/json`。普通设备签名请求体上限为 64 KiB。中继节点用量上报使用独立的节点认证和 128 KiB 上限，见第 7 节。
- 鉴权分三类：
  - **公开**：无需签名。
  - **引导**：按 [03 § 4](03-wire-formats.md#4-请求签名) 的引导规则，用请求体里的设备公钥验签。
  - **设备**：按 [03 § 4](03-wire-formats.md#4-请求签名) 用已登记的设备公钥验签。
- 成功返回 2xx。失败返回下面的结构，`message` 是可直接展示的中文：

```json
{"error": {"code": "rate_limited", "message": "操作过于频繁，请稍后再试", "retryAfter": 30}}
```

- 所有接口都可能返回 [§ 9](#9-错误码) 的通用错误。各接口只列出特有错误。

## 2. 服务信息与工作量证明

### `GET /api/v1/server/info`（公开）

```json
{
  "serverID": "<32 位 hex>", "name": "QuietDesk", "version": "0.1.0", "time": 1764460800,
  "registration": "closed",
  "webURL": "https://desk.example.com",
  "features": {"platformNetwork": true, "platformRelay": false, "idConnect": false, "personalLines": false},
  "certKeys": [{"kid": "c1", "pub": "<b64u>"}],
  "ticketKeys": [{"kid": "t1", "pub": "<b64u>"}],
  "policy": {"certTTL": 604800, "presenceInterval": 30,
             "minClient": {"macos": "", "windows": "", "ios": "", "android": ""}}
}
```

- `registration` 取 `closed`、`invite`、`open`。
- 按 `features` 中的可选字段启用对应入口，例如 `addressBook`、`organizations`、`sessionNotes`。旧服务器可以省略这些字段。可选的 `mailConfigured` 表示服务已配置邮件发送参数，实际送达仍取决于邮件服务。
- `minClient` 为空串表示不限制。客户端版本低于要求时，登录返回 `client_too_old`。

- 可选 `policy.idConnect` 为 `{"minCodeStyle":"alnum6","allowManual":false,"allowFixedPassword":true,"minFixedPassword":12}`。形态强度由低至高为 `digits6`、`alnum6`、`alnum8`。固定密码最短长度为 8 至 64 个 Unicode 码点。对象缺省时，最低形态为 `digits6`，允许手动更新和固定密码，最短长度为 8。对象存在时须提供合法的形态和长度，缺省的允许开关视为关闭。
- 仅超级管理员可在服务设置更改这项策略。更新提交时向存在活动设备的账号发布 `policy.changed`。客户端重新读取服务信息，按内核规范应用限制。

### `POST /api/v1/pow/challenge`（公开）

请求 `{"purpose": "register"}`，`purpose` 取 `register`、`login`、`forgot`、`deviceCode`。响应 `{"id": "...", "salt": "<b64u>", "bits": 18, "expiresAt": 1764460920}`。

## 3. 认证与设备登记

设备信息对象 `device` 在本节各接口中相同：

```json
{"uuid": "<deviceUUID>", "name": "书房的 Mac", "platform": "macos", "model": "Mac14,2",
 "appVersion": "0.8.0", "osVersion": "15.1", "signPub": "<b64u>",
 "caps": ["host", "viewer", "qdax1", "scope-full1"]}
```

登记成功的响应在本节各接口中相同，下称**登录响应**：

```json
{
  "account": {"id": "<accountID>", "username": "alice", "displayName": "Alice", "role": "user"},
  "device": {"uuid": "<deviceUUID>", "nid": 123456789, "name": "书房的 Mac"},
  "cert": "QDC1....", "certExp": 1765065600, "serverTime": 1764460800
}
```

登记规则：

- `uuid` 首次出现时分配新的设备 ID。同一 `uuid` 且公钥相同再次登录时沿用原设备 ID，即使换了账号。
- `uuid` 已存在但公钥不同时返回 `device_conflict`，内核应生成新的 `uuid` 重试一次。
- 账号的有效设备数达到上限时返回 `device_limit`。
- 登记成功后向账号下其他设备推送 `notice.newDevice` 与 `directory.changed`。

| 接口 | 鉴权 | 请求 | 响应 | 特有错误 |
| --- | --- | --- | --- | --- |
| `POST /auth/login` | 引导 | `{"username", "password", "totp"?, "pow"?, "device"}` | 登录响应 | `invalid_credentials`、`totp_required`、`totp_invalid`、`pow_required`、`account_disabled`、`email_unverified`、`device_limit`、`device_conflict`、`client_too_old` |
| `POST /auth/enroll` | 引导 | `{"token", "device"}` | 登录响应 | `token_invalid`、`device_limit`、`device_conflict`、`client_too_old` |
| `POST /auth/device-code` | 引导 | `{"device", "pow"}` | `{"userCode": "ABCD-2345", "pollToken": "...", "expiresAt", "interval": 3}` | `pow_required`、`pow_invalid`、`client_too_old` |
| `POST /auth/device-code/poll` | 引导 | `{"pollToken"}` | 202 `{"status": "pending"}`，或 200 登录响应 | `expired`、`denied`、`device_limit` |
| `POST /device/cert` | 设备 | 空对象 | `{"cert", "certExp"}` | 无 |

- `username` 也接受已验证的邮箱。
- `pow_required` 的错误体附带一个新挑战：`{"error": {...}, "challenge": {"id", "salt", "bits", "expiresAt"}}`。
- `totp` 接受 6 位动态码或一个恢复码。
- 设备码申请时尚无账号。服务按可信来源 IP 和已验证签名的公钥分别限流，不接受客户端声明的账号。已登录设备或网页确认时，服务从经认证的会话取得实际账号，并在待确认设备码转为已批准时按该账号限流。被限流时设备码仍可在原期限内处理。拒绝、重复确认、未批准轮询和最终一次性领取不重复占用账号配额。
- `/auth/device-code/poll` 的 `X-QD-Device` 与签名公钥必须与申请时相同。

注册、邮箱验证、找回密码、两步验证的开启都在网页完成，不提供设备接口。

### 新设备批准与两步验证策略

要求开启两步验证的账号若尚未完成初始化，设备登录、链接入网和批准后的设备码登记返回 `totp_setup_required`。错误不会签发设备证书。网页登录后可进入个人中心的两步验证设置。现有认证成功的设备继续按原有续证和撤销规则。

开启新设备批准后，密码登录和登录链接为未知或非活动的设备返回 HTTP 202 和 `{"status":"pending","approval":{…}}`。已有同账号活动设备持原私钥登录，或账号没有其他活动设备时，仍返回原有登录响应。设备码流程已经由当前账号活动设备或网页会话确认，沿用这次批准。

| 接口 | 鉴权 | 请求 | 响应 |
| --- | --- | --- | --- |
| `POST /auth/device-approval/poll` | 新设备引导签名 | `{"pollToken"}` | 202 等待中，或 200 既有登录响应 |
| `GET /enroll/approvals` | 活动设备 | 无 | `{"approvals":[{"id","name","platform","createdAt","expiresAt"}]}` |
| `POST /enroll/approvals/{id}` | 活动设备 | `{"approve":true}` 或假 | `{"ok":true}` |

初次等待响应的 `approval` 包含 `pollToken`、Unix 秒 `expiresAt` 与轮询间隔 `interval`。后续待处理轮询返回 HTTP 202 和 `{"status":"pending"}`。轮询绑定发起登记所用的设备签名。拒绝返回 `denied`，过期、消费或失效返回 `expired`。非当前账号的申请与未知申请统一返回 `not_found`。

## 4. 设备、目录与在线状态

兼容 Linux 的客户端可在 `GET /devices` 和 `GET /events` 的查询串加入 `linuxDevices=1`，并把完整查询串纳入设备签名。省略该值时，服务器会从目录过滤 Linux 设备，并从事件页过滤携带 Linux 平台的新设备和待审批事件。继续使用响应游标翻页。

| 接口 | 鉴权 | 请求 | 响应 |
| --- | --- | --- | --- |
| `GET /devices` | 设备 | 无 | 目录，见下 |
| `PATCH /devices/{uuid}` | 设备 | `{"name"}` | `{"ok": true}` |
| `DELETE /devices/{uuid}` | 设备 | 无 | `{"ok": true}` |
| `POST /presence` | 设备 | 在线状态，见下 | `{"ok": true, "interval": 30, "rev": 43}` |
| `POST /audit/sessions` | 设备 | 会话记录，见下 | `{"ok": true}` |

- `{uuid}` 只能是本账号的设备，否则返回 `not_found`。删除自己等同退出登录。
- 删除设备时，账号服务撤销该设备、删除其公共网络节点，并向账号下全部设备推送 `device.revoked` 与 `directory.changed`。
- 删除成功响应可附 `revokedAt`（Unix 秒），表示与撤销事件相同的事务时间。

**目录**

```json
{"rev": 42, "devices": [
  {"uuid": "<deviceUUID>", "nid": 123456789, "name": "书房的 Mac", "platform": "macos", "model": "Mac14,2",
   "appVersion": "0.8.0", "caps": ["host", "viewer", "qdax1", "scope-full1"],
   "online": true, "lastSeen": 1764460790,
   "sharing": true, "port": 5908, "udp": true, "accountDirect": true,
   "lan": ["192.168.1.5"],
   "lines": [{"line": "platform", "ip": "100.64.0.5"}],
   "relay": {"node": "r1", "online": true},
   "idConnect": {"accept": true}}
]}
```

- 目录只包含本账号未撤销的设备，含请求方自己。
- 可选的 `permissions` 只返回当前请求账号的 `idConnectIn` 与 `idConnectOut`。未附这些字段时沿用旧版的默认允许；会话申请和握手仍以服务校验结果为准。
- 支持 `features.deviceRecordID` 的服务可接收本机在线上报中的可选 `nativeDeviceID`。服务只在同账号目录中下发该安装自己声明的标识，用于和已经保存的本地连接记录匹配。如果它与同账号其他设备的原生标识或账号设备 UUID 冲突，目录省略冲突的原生标识。缺省时维持原有目录行为。
- `online` 为真表示 90 秒内收到过在线上报。离线设备的 `sharing`、`lan`、`lines`、`relay`、`idConnect` 省略。
- `lines[].ip` 对公共网络取账号服务向 Headscale 核实过的地址，对个人线路取设备上报的地址。

**在线上报**

```json
{"sharing": true, "port": 5908, "udp": true, "accountDirect": true,
 "lan": ["192.168.1.5"], "lines": [{"line": "platform", "ip": "100.64.0.5", "state": "running"}],
 "relay": {"node": "r1", "online": true}, "idConnect": {"accept": true, "confirm": false},
 "appVersion": "0.8.0", "caps": ["host", "viewer", "qdax1", "scope-full1"]}
```

- 设备每 `interval` 秒上报一次，状态变化时立即上报。`lan` 最多 4 项，只含单播地址。
- 上报内容与上次不同，或设备由离线变在线时，目录版本号加一并推送 `directory.changed`。
- `relay` 与 `idConnect` 是可选字段。

**会话记录**

账号服务将同账号会话上报保存为连接记录，按主控设备、被控设备和连接时间将两端上报合并为一条。管理后台「连接会话」和个人空间「连接记录」同时展示同账号连接与设备 ID 会话，保留期限按连接记录设置执行。

```json
{"peer": "<deviceUUID>", "role": "viewer", "mode": "account", "route": "line:platform",
 "startedAt": 1764460800, "endedAt": 1764461400, "result": "ok", "reason": "",
 "traffic": {"sent": 4096, "received": 8192, "directSent": 1024, "directReceived": 2048}}
```

可选的 `traffic` 记录本设备在本场会话的流量。旧客户端省略它，旧服务端忽略它。`sent`、`received` 分别为本设备经过直连、中继和组网发送、接收的总字节数，包含控制、媒体和文件通道。`directSent`、`directReceived` 是其中不经过中继节点或组网（公共线路、个人线路）的部分，包括局域网、公网直连（含回拨）和打洞 P2P。四项均为 0 至 2^50（含）的整数，直连值超过对应总量时截到总量。

直连两项须同时提供或同时省略。省略时，服务端按本次上报方自己的 `route` 推断。主控的 `lan`、`publicDirect` 和被控的 `lan` 按全部直连计算，其他线路的直连量未知。总量和直连量分别合并，每个方向取发送端与接收端已报数值的较大值，再将两个方向相加。两端均无数据时保留未知状态。

主控端 `route` 取 `lan`、`publicDirect`、`line:<线路 ID>`、`relay`。被控端（`role: "host"`）确认连接来自本机线路转接、但转接层未提供线路 ID 时，可以上报 `line`。`result` 取 `ok`、`failed`、`denied`。同账号会话结束后尽力上报，失败不重试。

## 5. 事件

### `GET /api/v1/events?cursor=<n>&wait=<秒>`（设备）

- 有游标之后的事件时立即返回，否则最多等待 `wait` 秒（上限 25）后返回空列表。
- 首次调用不带 `cursor`，返回当前游标和空列表。

```json
{"cursor": 123, "events": [{"seq": 122, "type": "directory.changed", "data": {"rev": 43}}]}
```

- 游标过旧时返回 `{"reset": true, "cursor": 123}`，内核须重新拉取目录、线路和服务信息。
- 事件保留 24 小时。

| 事件 | 接收者 | 数据 | 内核的处理 |
| --- | --- | --- | --- |
| `directory.changed` | 账号下全部设备 | `{"rev"}` | 重新拉取目录 |
| `device.revoked` | 账号下全部设备 | `{"uuid","at"}` | 可选的 `at` 为撤销时的 Unix 秒；是自己则清除本机账号数据；否则更新目录并通知原生层清理该设备的会话凭据 |
| `account.signedOut` | 账号下全部设备 | `{"reason"}` | 清除本机账号数据 |
| `lines.changed` | 账号下全部设备 | `{"rev"}` | 重新拉取线路 |
| `policy.changed` | 有活动设备的活动账号，或退役节点对应的单台被控设备（定向重置） | 可选 `relayReset: true`，默认空对象 | 重新拉取服务信息。收到 `relayReset` 时废弃旧的平台中继登记和启动票据，即使同一批通知中已有新节点上线 |
| `notice.newDevice` | 账号下其他设备 | `{"uuid", "name", "platform", "at"}` | 放入通知列表 |
| `notice.deviceApproval` | 账号下其他活动设备 | `{"id","name","platform","createdAt","expiresAt"}` | 待批准提示，网页可处理申请 |
| `session.incoming` | 被控设备 | 见 [§ 7](#7-会话牵线与中继票据) | 记录来访事件 |
| `session.ended` | 会话双方 | `{"session", "reason"}` | 结束对应会话的心跳 |

## 6. 线路

| 接口 | 鉴权 | 请求 | 响应 | 特有错误 |
| --- | --- | --- | --- | --- |
| `GET /lines` | 设备 | 无 | 线路列表，见下 | 无 |
| `POST /lines/{id}/enroll` | 设备 | 空对象 | `{"mode": "authKey", "authKey", "expiresAt", "controlURL"?}` 或 `{"mode": "interactive"}` | `line_unavailable`、`capacity`、`upstream_error`、`not_found` |
| `POST /lines/{id}/node` | 设备 | `{"ip", "hostname"}` | `{"ok": true, "verified": boolean}` | `line_unavailable`、`not_found` |

```json
{"rev": 7, "lines": [
  {"id": "platform", "kind": "platform", "name": "公共网络", "controlURL": "https://hs1.example.com",
   "enrollment": "managed", "priority": 20, "hostname": "qd-123456789", "available": true, "reason": ""},
  {"id": "ln_ab12cd34ef56", "kind": "headscale", "name": "我的 Headscale", "controlURL": "https://hs.example.net",
   "enrollment": "shared_key", "priority": 10, "available": true, "reason": "", "credentialExpiresAt": 1765051200}
]}
```

- `GET /lines` 的请求已被客户端取消时，服务端结束处理而不写错误响应。客户端仍在等待、服务器内部查询失败时返回 `unavailable`（HTTP 503）。
- `priority` 越小越优先。个人线路默认 10，公共网络固定 20。
- `available` 为假时 `reason` 取 `capacity`（容量已满）、`disabled`（策略或线路停用）、`unhealthy`（实例异常）或 `credential_expired`（共享密钥已到期）。此时不得调用 `enroll`。共享密钥的可选 `credentialExpiresAt` 是 Unix 秒，供设备显示到期提醒。
- `kind` 为 `tailscale` 时 `controlURL` 为空串。
- 公共网络的账号在首次调用 `enroll` 时被分配到实例。入网响应中的可选 `controlURL` 是签发该密钥的公共实例地址，客户端应使用它。旧服务省略该字段时，重新读取 `GET /lines` 后再使用密钥。分配后 `controlURL` 不再变化，除非管理员迁移账号并推送 `lines.changed`。
- `managed` 签发一次性密钥，最长 10 分钟。`shared_key` 返回用户保存的密钥及到期时间。`interactive` 返回模式字段，无密钥。个人线路的列表只包含所属账号的记录，访问其他账号的 ID 与未知 ID 都返回 `not_found`。
- `/lines/{id}/node` 在节点上线或地址变化时调用。公共网络会向 Headscale 核实主机名为 `hostname` 的节点属于该账号且地址一致，核实失败时 `verified` 为假，目录里不出现该地址。
- 个人线路接受本人设备签名上报的单播地址，用 `verified: false` 标记。地址仅在设备在线且线路可用时进入同账号目录，任何跨账号临时互通均继续使用已核实的公共线路。

## 7. 会话牵线与中继票据

| 接口 | 鉴权 | 请求 | 响应 | 特有错误 |
| --- | --- | --- | --- | --- |
| `POST /sessions` | 设备 | `{"target": 123456789}` | 会话与线路，见下 | `target_unavailable`、`not_allowed`、`no_route`、`quota_exceeded` |
| `POST /sessions/{id}/heartbeat` | 设备 | `{"state": "active", "route": "relay"}` | `{"ok": true, "ttl": 90}` | `not_found` |
| `POST /sessions/{id}/end` | 设备 | `{"result", "seconds"}` | `{"ok": true}` | `not_found` |
| `POST /relay/nodes` | 设备 | `{"target": "<deviceUUID>", "node"?: "r2"}` | `{"nodes": [{"id", "name", "region"?}]}` | `not_allowed`、`not_found`、`relay_unavailable`、`rate_limited` |
| `POST /relay/tickets` | 设备 | 见下 | `{"node", "endpoint", "certSHA256", "deviceID", "ticket", "exp"}` | `relay_unavailable`、`not_allowed`、`not_found` |
| `POST /relay/usage` | 节点用量 HMAC | [03 § 12.4](03-wire-formats.md#124-中继限速与用量上报) 的累计上报 | `{"ok": true}` | `bad_signature`、`replay`、`bad_request` |

**申请会话**

```json
{"session": "s_...", "expiresAt": 1764460920,
 "host": {"nid": 123456789, "name": "客厅电脑", "platform": "windows"},
 "routes": [
   {"kind": "line", "line": "platform", "ip": "100.64.0.9", "port": 5908},
   {"kind": "relay", "node": "r1", "endpoint": "tls://relay.example.com:7443", "certSHA256": null,
    "deviceID": "<被控端 deviceUUID>", "ticket": "QDT1....", "udp": true}
 ]}
```

- 目标不存在、已撤销、离线、未共享、不接受 ID 连接、目标账号无权接受，都返回同一个 `target_unavailable`。
- 目标与请求方属于同一账号时返回 `not_allowed`，内核应改走同账号流程。
- `routes` 至少一项，按尝试顺序排列。`line` 项只在临时互通授权已写入并生效后才出现。
- 会话在 `expiresAt` 之前未收到任何心跳即过期。收到心跳后，90 秒内没有新的心跳即结束。
- 成功后向被控设备推送：

```json
{"session": "s_...", "expiresAt": 1764460920, "routes": ["line", "relay"],
 "viewer": {"uuid": "<deviceUUID>", "nid": 987654321, "name": "小李的手机", "platform": "ios",
            "account": "小李", "accountID": "<accountID>"}}
```

`viewer.account` 用于显示。可选 `viewer.accountID` 来自通过签名验证的主控身份，供被控端与握手设备证书的所属账号核对。事件仍只送达目标被控设备。

**心跳与结束**

- 主控与被控两端在握手通过后各自每 30 秒发一次心跳。`state` 取 `connecting`、`active`。
- 心跳的 `route` 取会话已获发的 `line` 或 `relay`，`line:platform` 等同于 `line`。
- `result` 取 `ok`、`bad_secret`、`denied`、`locked`、`failed`、`timeout`。被控端在握手失败时也要上报，服务端据此统计失败次数。[锁定与发起限制](../account.md#锁定与发起限制)
- 会话结束时账号服务撤销临时互通授权，并向另一端推送 `session.ended`。
- 服务端把主控提交的 `bad_secret` 记为 `failed`。主控先结束一个仍有效的会话时，被控端可以在原截止时间前补报一次 `bad_secret`。补报只记滥用计数与审计，已结束的会话及其授权保持结束。

**同账号平台中继节点切换**

- 仅当管理端启用 `features.clientRouteSwitch` 且平台中继可用时开放。支持切换的被控端在共享且允许同账号连接时，可在 `presence.relay` 附带 `switchable: true` 及 `additional` 节点 ID 数组。最多 8 个附加节点，不得重复或包含主节点。缺失字段沿用单节点行为。
- 对同账号另一台支持切换的在线设备调用 `POST /relay/nodes`，不带 `node` 列出可用节点。指定 `node` 时返回空数组，目标尚未登记该节点时向该设备投递 `relay.requested`，携带 `node` 和 20 秒后过期的 `expiresAt`。被控端验证票据并登记成功后上报 `additional`，主控等待目录更新后才能取得该节点的票据。
- 指定节点仍校验可用性、账号归属、设备状态、共享策略和主控配额。端点和证书指纹只取自服务端票据响应。不得将 `node` 与 `session` 或 `avoidNode` 同时使用。

**中继票据**

| 请求 | 条件 |
| --- | --- |
| `{"kind": "host"}` | 本机可作被控。返回本机所属中继节点的 `host` 票据 |
| `{"kind": "host", "avoidNode": "r1"}` | 仅在 `features.relayReselect` 为真时使用。优先分配其他健康节点，若无替代，仍可返回健康的原节点 |
| `{"kind": "viewer", "target": "<deviceUUID>"}` | 目标与本机同账号 |
| `{"kind": "host", "node": "r2"}` | 被控端具备切换能力并已在主节点上线，申请临时登记 |
| `{"kind": "viewer", "target": "<deviceUUID>", "node": "r2"}` | 同账号目标已在该节点登记，且允许切换 |
| `{"kind": "viewer", "session": "s_..."}` | 本机是该会话的主控端，会话未结束 |

`certSHA256` 为 `null` 表示节点使用系统可验证的证书。

- 初次分配宿主节点时，响应可含 `alternative` 对象。它仅提供一个备用节点的 `node` 和 `endpoint`，供无凭据的 TCP 测量。客户端改选后须取得新节点的有效票据，并按新响应校验证书。主控的目标节点始终受宿主登记约束。
- 主控票据和会话中的中继线路可带 `mux1: true`，表示近期通过认证的节点探测确认了票据与复用支持。客户端可在首条 TLS 上请求 `mux`，仍须核验 `muxReady` 的实际能力。字段缺失时沿用原流程。
- 主控票据响应和设备 ID 会话的中继线路可带布尔值 `udp`，表示所选节点是否支持 UDP 转发。设备目录中的 `udp` 只表示共享端当前的监听状态，媒体协商前可能为假。同账号线路缺少节点提示时，Apple 客户端通过已认证的 `nodeInfo` 或 `muxReady` 确认能力。明确为假时使用 TCP。实际选择 UDP 仍需双方完成加密探测。
- 账号内核在本地线路计划中可附带一次性的 `relayAttempt` 标识。客户端在 `relay.viewerTicket` 调用中携带该标识与 `purpose`，允许 `info`、`mux`、首次 `connect` 各使用一次本次计划的票据。复用窗口为 5 秒，剩余有效期须超过 5 秒，等待期间的刷新请求可合并。后续电路与 UDP 租约重新取票。该标识仅供本地调用，不能写入历史记录。

- 本账号当前 UTC 日用量达到有效上限时，新的 `viewer` 票据请求返回 `quota_exceeded`。`retryAfter` 为距下一 UTC 日的秒数。存在其他可用线路时计划省略平台中继并保留其他线路；只剩平台中继且因配额被拒时返回同一错误及中文说明。`host` 票据与既有电路不受此拒绝影响。
- 用量请求仅接受当前时间前后 300 秒内的签名，重复的节点随机数返回 `replay`。接收方在同一事务中校验归属、记录随机数及累计增量。新随机数重发已提交的累计值，成功返回且不会增加已累计用量。不能将上报体的设备 ID 作为账号归属依据。

## 8. 其他

| 接口 | 鉴权 | 请求 | 响应 | 说明 |
| --- | --- | --- | --- | --- |
| `POST /enroll/tokens` | 设备 | 空对象 | `{"token", "link", "expiresAt"}` | 生成登录链接，供新设备扫码 |
| `GET /enroll/device-code/{userCode}` | 设备 | 无 | `{"device": {"name", "platform", "model", "ip", "createdAt"}}` | 查看待确认的设备，错误 `not_found` |
| `POST /enroll/device-code/{userCode}/approve` | 设备 | `{"approve": true}` | `{"ok": true}` | 同意或拒绝 |
| `POST /web/link` | 设备 | 空对象 | `{"url", "expiresAt"}` | 一次性网页登录链接，60 秒内有效 |
| `GET /relay-configs` | 设备 | 无 | `{"rev", "nodes": [{"id", "name", "address", "accessKey", "certSHA256"}]}` | 账号同步的自托管中继节点 |
| `POST /reports` | 设备 | `{"targetNID"或"session", "reason", "note"?}` | `{"id"}` | 举报本设备有证据的会话对端 |

- 支持同步的服务在 `/server/info` 可选功能中声明 `features.relayConfigs: true`。缺少该能力时客户端保留手动节点设置。
- `/relay-configs` 仅返回已签名设备所属账号的节点。账号的 `personalLines` 权限关闭时返回空数组。节点与权限变化使用同一个 `lines.changed` 订阅信号。
- `id` 为 `rc_` 加 16 字节随机值的无填充 Base64URL。服务返回标准化的 `tls://` 地址和 64 位小写十六进制接入码。可选的 `certSHA256` 为 64 位小写十六进制叶证书摘要，缺少时使用系统信任。响应带 `Cache-Control: no-store`。

### 8.1 举报与滥用控制

- `features.reports: true` 表示支持举报。请求恰好提供一个 `targetNID`（数字设备 ID）或 `session`（会话 ID）。`reason` 取 `spam`、`harassment`、`fraud`、`other`，可选 `note` 最长 500 个 Unicode 字符。返回的 `id` 是举报 UUID。
- 账号和请求签名设备必须是会话一方，并且会话已经开始，或者存在该会话向主机签发的定向来访事件。只准备或已丢弃的会话不构成证据。设备 ID 形式按该记录解析实际对端。未知和无权访问使用同一个 `not_found`。
- IP 黑名单覆盖公开账号接口、设备引导接口和网页认证入口。命中返回常规 `rate_limited`，重试提示按入口的普通限流配置生成。现有设备接口仍用原有设备签名和限流。域名黑名单对公开注册按规范化后的完整邮箱域名匹配，提示更换邮箱。
- 封禁设备时撤销原登记。已撤销凭据调用已登记接口返回 `device_revoked`，相关 UUID 或公钥重新登记时返回 `account_disabled`。
- 纪律性账号封禁发布 `account.signedOut`，`reason` 为 `account_banned`。在途已签名事件请求可以收到终止事件，后续使用已撤销设备凭据的请求仍按 `device_revoked` 拒绝。封禁到期后允许重新认证。

### 个人地址簿和会后留言

| 设备签名接口 | 用法 |
| --- | --- |
| `POST /address-book/pull` | 提交 `scope`（含 `serverID`、`accountID`）和 `after`。按 `cursor` 与 `more` 读取后续页，处理删除项及服务端的 `reset`。 |
| `POST /address-book/write` | 提交 `scope`、`mutationID`、设备或分组的 `ref`、`baseVersion`，以及 `value` 或删除标记。收到 `conflict` 时核对当前版本，重试同一次写入可沿用原请求。 |
| `POST /sessions/notes` | 使用 `action`。列表只传 `list`，其他操作同时传 `session`。被控端在活动会话中 `allow`，主控端在成功结束后以 `send` 提交一次 `body`。被控端 `open` 后看到正文。双方可用 `cancel` 撤销未打开的授权或留言，或用 `delete` 删除已打开的留言。 |

留言绑定普通设备 ID 会话中的账号、设备和登记状态，有效期从授权起七天。正文为非空 UTF-8 文本，去除首尾空白后最多 2,048 字节。[地址簿数据类型](../../account/wire/address_book.go) · [留言数据类型](../../account/wire/session_notes.go)

## 9. 错误码

| HTTP | `code` | 含义 |
| --- | --- | --- |
| 400 | `bad_request` | 请求格式或字段不合法 |
| 400 | `clock_skew` | 设备时间偏差过大。错误体附 `serverTime` |
| 401 | `bad_signature` | 请求签名无效或随机数重复 |
| 401 | `device_revoked` | 设备已被移除。内核须清除本机账号数据 |
| 401 | `invalid_credentials` | 用户名或密码错误 |
| 401 | `totp_required` / `totp_invalid` | 需要或未通过两步验证 |
| 403 | `account_disabled` / `email_unverified` | 账号被禁用或邮箱未验证 |
| 403 | `not_allowed` | 账号或设备无权执行该操作 |
| 403 | `totp_setup_required` | 需先在网页个人中心开启两步验证 |
| 403 | `denied` | 设备码或新设备批准被拒绝 |
| 404 | `not_found` | 资源不存在或不属于本账号 |
| 404 | `target_unavailable` | 目标设备不可连接 |
| 409 | `device_conflict` / `device_limit` | 设备标识冲突，或设备数达到上限 |
| 409 | `no_route` | 没有可用线路 |
| 409 | `replay` | 平台中继用量请求的节点随机数已经使用 |
| 409 | `line_unavailable` / `capacity` | 线路不可用或容量已满 |
| 410 | `expired` / `token_invalid` | 设备码或登录链接已失效 |
| 426 | `client_too_old` | 客户端版本低于要求 |
| 428 | `pow_required` / `pow_invalid` | 需要或未通过工作量证明 |
| 429 | `rate_limited` / `quota_exceeded` | 触发限流或配额。带 `retryAfter` |
| 502 | `upstream_error` | Headscale 或 Tailscale 接口调用失败 |
| 503 | `relay_unavailable` / `unavailable` | 平台中继不可用，或服务暂不可用 |

## 10. 限流默认值

可在后台调整。按来源 IP 的限流在反向代理之后使用可信的转发头。

| 对象 | 默认上限 |
| --- | --- |
| 登录失败 | 每账号 15 分钟 5 次，之后每次失败等待时间翻倍，上限 15 分钟。每 IP 每分钟 10 次 |
| 注册 | 每 IP、规范化用户名及规范化邮箱各每小时 5 次 |
| 邮件验证码 | 每个规范化邮箱每小时 5 封。找回密码申请另按来源 IP 每分钟 10 次 |
| 设备码 | 申请按每 IP、每签名公钥各每小时 20 次，批准按每个已认证账号每小时 20 次 |
| 设备接口 | 每设备每分钟 600 次 |
| 申请会话 | 每账号每小时 20 次；每账号对同一目标每小时 6 次；每账号并发 3 个 |
| ID 连接来源 | 每设备每小时 20 次；每来源 IP 每小时 120 次。设备限额随设备 UUID 保留，来源 IP 使用可信代理策略 |
| 入网密钥 | 每设备每线路每小时 12 次 |
| 举报 | 每账号滚动 24 小时 10 条已接受的举报 |

注册身份额度使用与登记相同的用户名、邮箱规范化规则，在工作量证明通过后、查询账号或邮箱是否存在前合并检查。注册三个维度共用注册限流设置。找回密码来源额度使用登录来源限流设置，且与登录分别计数。设备码三个维度共用设备码限流设置，分别计数。

## 平台中继节点可见性

同时启用平台中继与节点可见性时，`/server/info` 返回 `features.platformRelayList: true`，登录设备的 `GET /api/v1/lines` 可返回 `platformRelays`，按 ID 升序最多 32 项。每项仅含 `id`、`name`、可选 `region` 和 `state`（`ready`、`disabled`、`unavailable`）。关闭、无节点或读取失败时省略列表。

`POST /api/v1/relay/tickets` 的宿主请求可用 `avoidNodes` 硬排除最多 32 个不同的合法节点 ID，不能与 `node` 同用，不依赖可见性。主备候选和 `avoidNode` 的回退均遵守排除集合。全部排除返回 `relay_unavailable`，参数非法返回 `bad_request`。
