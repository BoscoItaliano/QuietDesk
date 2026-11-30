# 06 账号内核

[返回索引](README.md) · [架构](02-architecture.md) · [线格式](03-wire-formats.md) · [服务端接口](04-server-api.md) · [四端接入](07-clients.md)

账号内核是 `account/kernel`，四端共用的 Go 库。本文的 [§ 4 状态快照](#4-状态快照) 与 [§ 5 桥接操作](#5-桥接操作) 是原生层的编程接口，属于规范。其余章节是内部设计。

## 1. 职责与边界

内核负责：

- 与账号服务的全部通信：请求签名、证书固定、工作量证明、时钟校正、重试。
- 设备密钥、设备证书及其续期。
- 设备目录、事件长轮询、在线上报。
- 账号线路节点的创建、入网、续期、发布共享端口、打开回环转接口。
- 生成线路计划。
- `QDAX1` 握手的两端状态机与全部密码学。
- （阶段二）验证码的生成、更新、校验与锁定，会话心跳，中继票据的申领与缓存。

内核不做：

- 界面、系统权限、屏幕采集、会话传输。
- 保存存储密钥。存储密钥由原生层在启动时传入。
- 直接依赖 tsnet。节点能力通过 [§ 7](#7-线路与节点控制器) 的接口注入，由 `tailnet/internal/accountnode` 实现。

## 2. 启动、传输与并发

**桌面端**

- 启动：`QuietDeskTailnet --account --state-dir <绝对路径>`。
- 传输：标准输入输出，每行一个 JSON 对象，单行上限 1 MiB。
- 请求 `{"id": 12, "op": "account.state", "params": {}}`。响应 `{"id": 12, "result": {}}` 或 `{"id": 12, "error": {"code": "not_logged_in", "message": "尚未登录账号"}}`。
- `id` 为正整数，由原生层分配。内核并发处理请求，响应顺序不保证，原生层按 `id` 匹配。
- 第一个请求必须是 `account.start`。在此之前其他操作返回 `not_started`。
- 标准输入关闭时内核停止全部节点并退出。

**移动端**

```c
char *qd_account_start(const char *cfg_json);                     /* {"ok":true,"handle":1} 或 {"ok":false,"error":"..."} */
char *qd_account_request(uint64_t handle, const char *req_json);  /* 与桌面端相同的请求与响应对象 */
void  qd_account_stop(uint64_t handle);
```

- 返回的字符串用现有的 `qd_tailnet_free_string` 释放。
- `cfg_json` 即 `account.start` 的参数，另加 `stateDir`。
- `qd_account_request` 可从任意线程并发调用。返回 `accepted` 的操作在内核中异步执行。要求在同次响应返回网络结果的操作由原生层在后台线程调用，内核为请求设置超时。握手操作只做短时计算。

**启动参数**

```json
{"storageKey": "<b64，32 字节>",
 "device": {"name": "书房的 Mac", "platform": "macos", "model": "Mac14,2", "appVersion": "0.8.0",
            "osVersion": "15.1", "caps": ["host", "viewer", "qdax1", "scope-full1"]},
 "defaultServer": "", "foreground": true}
```

- 桥接操作里的二进制字段一律使用带填充的标准 Base64，本文记作 b64。这与线格式里的 b64u 不同，是为了让 Swift、Rust、Java 直接用系统解码器。
- `defaultServer` 是构建时内置的默认服务器地址，可为空。仅在本机尚未保存服务器地址时生效。
- `device.name` 变化时原生层重新调用 `account.start` 无效，应调用 `account.devices.rename`。

**耗时操作**

登录、入网、拉取目录都是异步的。相应操作立即返回 `{"accepted": true}`，进度与结果写入状态快照。原生层用 `account.state` 带上次的 `rev` 轮询：前台每 1 秒，后台每 5 秒。

## 3. 本机存储

- 状态文件 `<状态目录>/kernel.state`：`0x01 || 随机数(12) || AES-256-GCM(存储密钥, 随机数, aad = "QuietDesk kernel state v1", JSON)`。
- 写入方式：同目录临时文件，写完同步后原子替换。目录权限 0700，文件 0600。
- 内容：服务器地址与固定指纹、服务信息缓存、`deviceUUID`、设备私钥种子、账号、设备证书、线路与节点状态、本机设置、目录缓存、事件游标，以及阶段二的验证码设置与锁定状态。
- 文件无法解密或版本不识别时，改名为 `kernel.state.corrupt-<时间>` 保留，按未登录启动，并在通知里说明。
- 线路节点的状态目录是 `<状态目录>/lines/<线路 ID>/`，由节点控制器管理。
- 退出登录时删除账号、证书、目录缓存、线路状态目录和验证码设置，保留服务器地址、`deviceUUID` 与设备密钥。

## 4. 状态快照

`account.state` 返回完整快照。任何字段变化都会使 `rev` 增加。

```json
{
  "rev": 57,
  "phase": "loggedIn",
  "server": {"url": "https://desk.example.com", "name": "QuietDesk", "reachable": true, "pinned": false,
             "registration": "open", "webURL": "https://desk.example.com",
             "features": {"platformNetwork": true, "platformRelay": false, "idConnect": false, "personalLines": false}},
  "login": {"stage": "idle", "userCode": "", "expiresAt": 0, "error": null},
  "account": {"id": "<accountID>", "username": "alice", "displayName": "Alice"},
  "device": {"uuid": "<deviceUUID>", "nid": 123456789, "name": "书房的 Mac", "certExp": 1765065600},
  "lines": [{"id": "platform", "kind": "platform", "name": "公共网络", "enrollment": "managed", "enabled": true,
             "state": "running", "ip": "100.64.0.5", "authURL": "", "message": "", "peers": 3}],
  "devices": [{"uuid": "<deviceUUID>", "nid": 987654321, "name": "客厅电脑", "platform": "windows", "model": "",
               "appVersion": "0.8.0", "self": false, "online": true, "lastSeen": 1764460790, "status": "connectable"}],
  "settings": {"accountDirect": true, "confirmAccountDirect": false},
  "revoked": ["<deviceUUID>"],
  "notices": [{"id": "n1", "type": "newDevice", "text": "新设备「小李的手机」已登录", "at": 1764460800}]
}
```

| 字段 | 取值与含义 |
| --- | --- |
| `phase` | `loggedOut`、`loggingIn`、`loggedIn`、`suspended`（账号被停用）。未登录时 `account`、`device.nid`、`lines`、`devices` 为空 |
| `server.reachable` | 最近一次请求是否成功。为假时界面显示"无法连接账号服务" |
| `login.stage` | `idle`、`working`、`deviceCode`（正在等待确认，`userCode` 有效）、`failed`（`error` 有效） |
| `lines[].state` | `disabled`、`starting`、`needsLogin`、`needsApproval`、`running`、`unavailable`、`error`。`message` 是可直接展示的中文说明 |
| `lines[].authURL` | 需要网页登录时的地址，已校验属于该线路的控制服务器 |
| `devices[].status` | `connectable`、`notSharing`、`offline`、`needsUpgrade`、`viewerOnly`。由内核根据在线、共享、`accountDirect` 与能力标记计算 |
| `revoked` | 最近 24 小时内被移出账号的设备。旧版原生层可据此清理凭据 |
| `revokedAt` | 可选的设备 UUID 到最近一次撤销时间（Unix 秒）的本地映射。原生层按时间增量清理对应的已有会话和凭据，设备重新加入后仍保留旧凭据的撤销时间 |
| `devices[].nativeDeviceID` | 可选的本机连接标识。只用于对应已经保存的配对记录，不用于选路或认证 |
| `notices[].type` | `newDevice`、`signedOut`、`stateReset`、`clock`、`lineExpiring` |

`devices[].status` 的判定顺序：离线为 `offline`；能力不含 `host` 为 `viewerOnly`；能力不含 `qdax1` 为 `needsUpgrade`；未共享或未开启「允许本账号设备直接连接」为 `notSharing`；其余为 `connectable`。

阶段二在快照中增加 `idConnect` 与 `incoming`，见 [§ 9](#9-验证码与-id-连接阶段二)。阶段三增加 `relayConfigs`，见 [§ 10](#10-个人线路与配置同步阶段三)。

## 5. 桥接操作

未列出的参数都是必填。结果列写"成功"的表示 `{"ok": true}`。

### 5.1 生命周期与服务器

| 操作 | 参数 | 结果 | 说明 |
| --- | --- | --- | --- |
| `account.start` | 启动参数 | `{"rev"}` | 仅桌面端 |
| `account.state` | `{"since"?}` | 快照，或 `{"rev", "unchanged": true}` | |
| `account.setForeground` | `{"foreground"}` | 成功 | 移动端进入后台时暂停线路与轮询 |
| `account.server.set` | `{"url", "fingerprint"?}` | `{"name", "registration", "needsPin": false}`，或 `{"needsPin": true, "fingerprint"}` | 探测服务信息。证书不被系统信任时返回指纹，用户核对后带 `fingerprint` 再调一次 |
| `account.server.clear` | 空对象 | 成功 | 仅未登录时可用 |

### 5.2 登录与设备管理

| 操作 | 参数 | 结果 | 说明 |
| --- | --- | --- | --- |
| `account.login.password` | `{"username", "password", "totp"?}` | `{"accepted": true}` | 需要两步验证时 `login.error.code` 为 `totp_required` |
| `account.login.link` | `{"link"}` | `{"accepted": true}` | 链接自带服务器地址与指纹 |
| `account.login.deviceCode` | 空对象 | `{"userCode", "expiresAt"}` | 内核自行轮询直到确认、拒绝或过期 |
| `account.login.cancel` | 空对象 | 成功 | |
| `account.logout` | 空对象 | 成功 | 先尽力通知账号服务，本机数据一定清除 |
| `account.devices.rename` | `{"uuid", "name"}` | 成功 | |
| `account.devices.remove` | `{"uuid"}` | 成功 | 不能移除自己，移除自己用 `account.logout` |
| `account.enroll.createLink` | 空对象 | `{"link", "expiresAt"}` | 原生层据此生成二维码 |
| `account.enroll.lookup` | `{"userCode"}` | `{"device": {"name", "platform", "model", "ip", "createdAt"}}` | |
| `account.enroll.approve` | `{"userCode", "approve"}` | 成功 | |
| `account.webLink` | 空对象 | `{"url"}` | 原生层用系统浏览器打开 |
| `account.settings.set` | `{"accountDirect"?, "confirmAccountDirect"?}` | 新的 `settings` | |
| `account.notices.dismiss` | `{"id"}` | 成功 | |

### 5.3 被控状态、线路与选路

| 操作 | 参数 | 结果 | 说明 |
| --- | --- | --- | --- |
| `account.host.set` | `{"sharing", "port", "udp", "lan"}` | 成功 | 原生层在共享状态、端口或本机地址变化时调用。内核据此发布端口并上报在线状态 |
| `account.line.setEnabled` | `{"line", "enabled"}` | 成功 | 仅影响本机 |
| `account.line.login` | `{"line"}` | 成功 | 请求交互线路网页登录，登录地址由后续账号快照提供 |
| `account.routes` | `{"uuid"}` | 线路计划，见下 | 同账号目标。阶段二接受 `{"nid"}` |
| `account.line.open` | `{"line", "ip", "port"}` | `{"localPort"}` | 打开到对端的回环转接口，TCP 与 UDP 同端口 |
| `account.line.path` | `{"localPort"}` | `{"path"?}` | 仅查询当前账号拥有的转接端口。已观测路径为 `p2p` 或 `derp`，未知时省略。 |
| `account.line.close` | `{"localPort"}` | 成功 | |
| `account.session.report` | [04 § 4](04-server-api.md#4-设备目录与在线状态) 的会话记录 | 成功 | 同账号会话结束后调用 |

线路计划：

```json
{"mode": "account",
 "target": {"uuid": "<deviceUUID>", "nid": 987654321, "name": "客厅电脑", "platform": "windows"},
 "routes": [
   {"kind": "lan", "host": "192.168.1.9", "port": 5908},
   {"kind": "line", "line": "platform", "ip": "100.64.0.9", "port": 5908}
 ]}
```

没有任何线路时返回错误 `no_route`，`message` 说明原因（对方离线、未共享、双方没有共同线路）。

### 5.4 握手

| 操作 | 参数 | 结果 |
| --- | --- | --- |
| `qdax.viewer.start` | `{"mode": "account", "uuid"}` | `{"session", "send"}` |
| `qdax.viewer.step` | `{"session", "recv"}` | `{"send"?, "done", "result"?}` |
| `qdax.host.start` | 空对象 | `{"session"}` |
| `qdax.host.step` | `{"session", "recv"}` | `{"send"?, "done", "decision"?, "rejected"?}` |
| `qdax.host.finish` | `{"session", "allow", "cred"?}` | `{"send", "done": true}` |
| `qdax.cancel` | `{"session"}` | 成功 |

- `send` 与 `recv` 是一帧的载荷，b64。原生层按 [03 § 9.1](03-wire-formats.md#91-传输与分帧) 加上长度后收发。
- 握手会话在内核里保留 90 秒，超时自动清除。
- 主控端：`start` 返回 `V1`；收到 `H1` 后 `step` 返回 `V2`；收到 `H2` 后 `step` 返回 `done` 与 `result`。校验失败时 `step` 返回错误，原生层关闭连接并换下一条线路。

```json
{"done": true, "result": {"ok": true,
  "cred": {"id": "<UUID>", "key": "<b64，32 字节>", "scope": "full", "exp": 1765065600, "persistent": false},
  "host": {"uuid": "<deviceUUID>", "nid": 987654321, "name": "客厅电脑", "platform": "windows"}}}
```

```json
{"done": true, "result": {"ok": false, "reason": "not_allowed", "message": "对方未允许此类连接", "retryAfter": 0}}
```

- 被控端：收到 `V1` 后 `step` 返回 `H1`。收到 `V2` 后有两种结果。
  - 内核自行拒绝：返回 `{"send": "<H2>", "done": true, "rejected": {"reason": "bad_secret"}}`，原生层只需发出 `send`。
  - 需要原生层决定：返回 `decision`，此时没有 `send`。

```json
{"done": false, "decision": {"mode": "account", "action": "approve", "scope": "full", "exp": 1765065600,
  "expiresInMs": 43198000,
  "peer": {"uuid": "<deviceUUID>", "nid": 123456789, "name": "书房的 Mac", "platform": "macos",
           "account": "Alice", "sameAccount": true}}}
```

- `action` 为 `approve` 时原生层直接放行，为 `confirm` 时先弹出确认面板。
- `expiresInMs` 是可选的本地桥接字段。内核校验通过后，用服务端校正时钟计算距 `exp` 的剩余时间，向下取整为毫秒。内核只为至少剩余 1 毫秒的凭据返回放行决定。原生层从提交 `V2` 给 `qdax.host.step` 前记录的单调时钟起点计时。发送给对端的 `H2` 保留原 `exp`，不携带 `expiresInMs`。旧桥接响应可以省略此字段。
- 放行：原生层生成凭据 ID 与 32 字节密钥，以 `decision.scope` 与 `decision.exp` 登记到会话凭据表，再调用 `qdax.host.finish`，`allow` 为真并带上 `cred`。
- 拒绝或确认超时：调用 `qdax.host.finish`，`allow` 为假。
- `qdax.host.finish` 返回的 `send` 是 `H2`，原生层发出后关闭连接。如果等待确认期间设置、登录或撤销状态发生变化，内核可以结束握手并返回错误，原生层应移除本次尚未交付的凭据。
- 内核在握手证明通过后优先用近期同步的目录核对账号归属。目录不足以判定时，在线情况下可短暂等待有时限的后台刷新；服务不可达时沿用已验证的证书与本机撤销记录。会话凭据必须有尚未到期的有效期。

## 6. 登录与会话维护

- **服务器探测。** `account.server.set` 请求 `/server/info`。TLS 校验失败且原因是证书不被信任时，取叶证书指纹返回给原生层。固定指纹后，后续连接只接受该叶证书。
- **登录。** 三种方式最终都得到登录响应。内核保存账号与证书，记录 `serverID` 与证书公钥集合，然后并行拉取线路与目录、启动事件循环与在线上报。
- **`device_conflict`。** 生成新的 `deviceUUID` 与设备密钥后重试一次。
- **工作量证明。** 设备码申请先取挑战再求解。每个设备身份的登录收到 `pow_required` 时，用错误体里的挑战求解后重试一次。若按上述规则更换设备身份，新身份可使用新的挑战。
- **时钟。** 使用服务信息或登录响应中的服务器时间更新偏移，其余响应使用已认证 HTTP 响应的 `Date`。缺少可信时间时保留已知偏移。请求签名与证书校验都用校正后的时间。收到 `clock_skew` 时更新偏移并重试一次。
- **证书续期。** 剩余有效期不足一半时调用 `/device/cert`。失败按 1、5、15、60 分钟退避。证书过期后握手操作返回 `cert_expired`，快照里给出通知。
- **事件循环。** 长轮询 `/events`。断开后按 1 至 30 秒指数退避重连。收到 `reset` 时全量同步。
- **在线上报。** 每 `presenceInterval` 秒一次，本机状态变化时立即上报。移动端在后台时停止。
- **撤销。** 收到指向自己的 `device.revoked`、`account.signedOut`，或任一请求返回 `device_revoked` 时，执行与退出登录相同的本机清理，并加入 `signedOut` 通知。
- **账号停用。** 请求返回 `account_disabled` 时进入 `suspended`，停止线路，保留本机数据，每 5 分钟探测一次是否恢复。
- **离线。** 请求失败不改变 `phase`，只把 `server.reachable` 置为假。目录缓存、证书和线路继续可用。

### 阶段四登录状态

- 设备登录收到 `totp_setup_required` 时，快照的失败状态提供现有登录错误说明和可选 `login.webURL`。网页入口从已验证的账号服务地址派生，指向开启两步验证的流程。
- 首次设备批准使用 `login.stage=waitingApproval`、可选的 `login.message` 和原有 `expiresAt`。轮询令牌只保留在当前登录进程内，轮询使用申请设备的引导签名。只有收到并验证完整登录响应时才进入已登录；拒绝、超时和本机取消通过原有登录入口展示。
- 已登录设备通过 `account.approvals {}` 读取本账号的待批准申请，通过 `account.approval.decide {"id","approve"}` 同意或拒绝。新申请进入现有通知列表，用户可从通知前往网页管理。

## 7. 线路与节点控制器

```go
type LineConfig struct {
    ID         string // "platform" 或 "ln_..."
    Kind       string // platform / headscale / tailscale
    ControlURL string // tailscale 为空
    Hostname   string
}

type NodeStatus struct {
    State   string // tsnet 的 BackendState：NoState、NeedsLogin、NeedsMachineAuth、Starting、Running、Stopped
    IP      string
    AuthURL string
    Peers   int
}

type NodeController interface {
    Ensure(cfg LineConfig) error                               // 创建并启动节点，已存在则核对配置
    Login(lineID, authKey string) (NodeStatus, error)          // authKey 为空表示网页登录
    Status(lineID string) (NodeStatus, error)
    PeerOnline(lineID string, ip netip.Addr) (found, online bool, err error)
    Share(port uint16, udp bool) error                         // 对全部运行中的节点生效，port 为 0 表示停止发布
    Open(lineID string, ip netip.Addr, port uint16) (uint16, error)
    Close(localPort uint16) error
    Stop(lineID string) error                                  // 停止此节点与其转接口，保留登录状态
    Logout(lineID string) error
    Remove(lineID string) error                                // 停止节点并删除状态目录
    StopAll() error                                             // 停止所有节点与转接口，保留登录状态
}
```

线路协调循环每 15 秒运行一次，并在线路列表、前后台、共享状态变化时立即运行：

1. 对服务端列表里 `available` 为真、本机未停用的每条线路调用 `Ensure`。移动端在后台时跳过全部线路并停止节点。
2. 读取 `Status`：
   - `Running`：地址有变化时调用 `/lines/{id}/node`。
   - `NeedsLogin`：`managed` 与 `shared_key` 线路调用 `/lines/{id}/enroll` 取密钥后 `Login`。同一线路两次入网尝试之间至少间隔 60 秒，连续失败按 1、5、15 分钟退避。`interactive` 线路等待用户触发。
   - `NeedsMachineAuth`：状态显示"等待管理员批准设备"。
3. 服务端已删除或停用的个人线路调用 `Logout` 与 `Remove`。本机单独关闭时调用 `Stop`，下次启用可继续使用已有登记。
4. 被控状态为共享中时调用 `Share(port, udp)`，否则 `Share(0, false)`。

公共网络节点的主机名使用服务端下发的 `hostname`。公共入网密钥只能交给响应中指定的控制服务器。旧服务未附该地址时，先重新拉取线路；无法确定地址时放弃该密钥。个人线路节点主机名为 `quietdesk-` 加本机规范化设备名。本人上报的个人地址得到 `ok:true` 即登记成功，公共地址仍须 `verified:true`。个人密钥只交给当前线路配置的控制服务器。节点密钥到期后 tsnet 回到 `NeedsLogin`，循环自动重新入网，满足 R-LINE-04。

## 8. 选路

`account.routes` 对同账号目标的生成规则：

1. 目标必须在目录里、在线、`status` 为 `connectable`。否则返回 `no_route` 并说明原因。
2. `lan`：目标上报的局域网地址，最多 3 个，IPv4 在前。本机没有任何非回环地址时省略。
3. `line`：本机节点为 `running` 且目标在该线路有地址的线路，按 `priority` 升序。对每条线路调用 `PeerOnline`，只保留网络视图里存在且在线的对端。
4. `relay`（阶段二）：本地桥接请求明确支持票据线路、平台中继可用且目标已登记时附在最后。旧请求省略标志时沿用原线路种类。

原生层的执行规则见 [02 § 6](02-architecture.md#6-选路)。

## 9. 验证码与 ID 连接（阶段二）

### 9.1 本机设置与状态

快照增加：

```json
"idConnect": {"available": true, "reason": "",
  "permission": "all", "verify": "temp", "codeStyle": "alnum6", "rotate": "afterSession",
  "code": "K7M4QX", "codeIssuedAt": 1764460800, "hasPassword": false,
  "lockedUntil": 0, "lockAfterSession": false},
"incoming": [{"session": "s_...", "expiresAt": 1764460920,
  "viewer": {"uuid": "<deviceUUID>", "nid": 987654321, "name": "小李的手机", "platform": "ios", "account": "小李"}}]
```

| 字段 | 取值 |
| --- | --- |
| `permission` | `all`（其他人凭 ID + 验证码）、`confirm`（验证后还需本机同意）、`accountOnly`、`none` |
| `verify` | `temp`、`fixed`、`both` |
| `codeStyle` | `digits6`、`alnum6`、`alnum8` |
| `rotate` | `manual`、`afterSession`、`hourly`、`12h`、`daily` |
| `available` | 为假时 `reason` 说明原因：服务端未开启、账号无权、本机未共享 |

`permission` 为 `none` 时同账号直连也被拒绝，等同关闭 `accountDirect`。

已结束或过期的已知会话 ID 短时保存在本地快照的可选 `endedSessions`。原生层据此停止对应的活动会话与原生中继，账号内核关闭它持有的会话转接口。列表仅包含本机当前登录的会话。

### 9.2 操作

| 操作 | 参数 | 结果 | 说明 |
| --- | --- | --- | --- |
| `idconnect.set` | `{"permission"?, "verify"?, "codeStyle"?, "rotate"?, "lockAfterSession"?}` | 新的 `idConnect` | 改变 `codeStyle` 时立即换码 |
| `idconnect.setPassword` | `{"password"}`，空串表示清除 | 成功 | 只存哈希 |
| `idconnect.refreshCode` | 空对象 | `{"code"}` | |
| `account.routes` | `{"nid","ticketRelay"?}` 或 `{"uuid","ticketRelay"?}` | 线路计划 | 目标属于本账号时沿用同账号选路；否则向账号服务申请会话，`mode` 为 `code` 并带 `session`。启用 `ticketRelay` 表示调用方支持票据线路 |
| `account.line.open` | `{"line","ip","port","session"?}` | 回环端口 | 跨账号时提供会话 ID，且只能打开该计划授予的确切线路、地址和端口 |
| `qdax.viewer.start` | `{"mode": "code", "nid", "secret", "session"}` | 同 [§ 5.4](#54-握手) | |
| `session.begin` | `{"session", "role", "route"}` | 成功 | 握手通过后调用。内核开始每 30 秒发送心跳 |
| `session.claimTrusted` | `{"uuid","accountID"}` | `{"session"}` | 被控端用已经认证的长期 ID 凭据对应设备及账号，认领唯一有效来访。若没有唯一匹配，须重新申请会话 |
| `session.end` | `{"session", "result", "seconds"}` | 成功 | 会话结束或握手失败时调用。被控端据此按策略换码 |
| `session.flushEnd` | `{"session"}` | 成功 | 发出拒绝 H2 或确认发送失败后，用本地桥接回复的 `endSession` 提交。不调用也会在短暂等待后上报，网络失败在会话期限内重试 |
| `relay.hostTicket` | 空对象 | `{"node", "endpoint", "certSHA256", "deviceID", "ticket", "exp", "ownerKey"}` | 内核缓存票据，剩余不足 12 小时时换新 |
| `relay.viewerTicket` | `{"uuid"}` 或 `{"session"}` | `{"node", "endpoint", "certSHA256", "deviceID", "ticket", "exp"}` | |
| `relay.hostStatus` | `{"node", "online"}` | 成功 | 原生层上报本机在平台中继的登记状态 |

验证码模式的线路计划：

```json
{"mode": "code", "session": "s_...",
 "target": {"uuid": "", "nid": 123456789, "name": "客厅电脑", "platform": "windows"},
 "routes": [
   {"kind": "line", "line": "platform", "ip": "100.64.0.9", "port": 5908},
   {"kind": "relay", "node": "r1", "endpoint": "tls://relay.example.com:7443", "certSHA256": null,
    "deviceID": "<deviceUUID>", "ticket": "QDT1....", "udp": true}
 ]}
```

### 9.3 被控端校验与锁定

- 来访事件保存在 `incoming`，到期自动移除。验证码握手的 `sid` 必须命中其中一条，且主控设备与账号都要匹配实际签名证书。只有完成该检查的会话才能读取锁定与剩余重试时间。同一来访只授权一次验证码证明。合法来访先在其他线路抵达时，可以短暂等待事件同步。被控侧的握手决定附带可选的会话 ID 及主控 `accountID`，供原生层接入和授权记录使用。
- 现场确认：`permission` 为 `confirm` 时 `decision.action` 为 `confirm`，否则为 `approve`。确认面板的「同意并信任」由原生层处理：把凭据写入现有的已信任设备存储，`cred.persistent` 为真、`exp` 为 0。
- 校验 `secret`：`verify` 为 `temp` 只比对临时验证码，为 `fixed` 只比对固定密码，为 `both` 两者任一匹配即可。
- 锁定：连续 5 次 `bad_secret` 后，立即更换临时验证码并进入锁定。新码暂时无法生成时，停用旧码并保留锁定，等随机源恢复后生成新码。锁定时长为 5 分钟乘以 3 的"锁定级别"次方，上限 24 小时。每次锁定后级别加一。一次成功握手把失败计数与级别清零。24 小时内没有失败时级别清零。
- 固定密码无法更换，锁定期间一律拒绝。
- 每次 `bad_secret` 都通过 `session.end` 上报账号服务。

### 9.4 验证码更新

| `rotate` | 更新时机 |
| --- | --- |
| `manual` | 仅 `idconnect.refreshCode` |
| `afterSession` | 每次验证码模式的会话结束后（收到被控角色的 `session.end`） |
| `hourly`、`12h`、`daily` | 距 `codeIssuedAt` 超过相应时长后的下一次协调循环。有进行中的验证码会话时推迟到会话结束 |

锁定触发的更新与上表无关，总是执行。

### 9.5 被控端名单与服务器最低策略（阶段四）

本机按当前账号保存名单。模式为 `none`、`blacklist` 或 `whitelist`。两份名单各最多 200 项，条目为 `{"kind":"account","accountID":"<UUID>","label":"备注","addedAt":1764460800}` 或 `{"kind":"device","deviceID":123456789,"label":"备注","addedAt":1764460800}`。型号和显示名称不用于匹配。黑名单模式拒绝任一匹配，白名单模式要求至少一项匹配。两个列表和最近来访记录保存在已加密的账号状态里，用户退出时清除。

| 桥接操作 | 参数 | 结果 |
| --- | --- | --- |
| `idconnect.lists` | 空对象 | `{"mode","blacklist","whitelist"}` |
| `idconnect.list.mode` | `{"mode"}` | 更新后的名单状态 |
| `idconnect.list.add` | `{"list","kind","accountID"?,"deviceID"?,"label"?}` | 更新后的名单状态 |
| `idconnect.list.remove` | `{"list","kind","accountID"?,"deviceID"?}` | 更新后的名单状态 |
| `idconnect.list.blockVisit` | `{"id"}` | 按来访设备 ID 加入黑名单，返回名单状态 |

`idConnect` 快照可包含 `listMode`、`recentVisitors`、`restrictions`、`minFixedPassword` 和 `allowsFixedPassword`。`allowsFixedPassword` 缺省时允许编辑，只有服务策略禁止固定密码才为假。旧密码低于新下限时仍允许重新设置。最近至多 20 条来访按会话去重。条目为 `{"id","accountID","accountName","deviceID","deviceName","at","result"}`，其中 `id` 是已认证的会话 ID。已验证的现场确认可以先显示待处理，终止或过期刷新结果。账号证书与有效来访绑定前不保存记录。界面使用该会话 ID 调用 `report.submit`，服务端仍验证举报人参与关系。

限制条目为 `{"field","value","reason"}`，指出不可选的验证码形态、`verify` 或 `rotate` 值。内核在首次登录和 `policy.changed` 后重新验证并原子更新策略。形态过弱时升级并换码，手动模式被禁用时转为 `afterSession`，固定密码或 `both` 不合规时改为 `temp`。保留旧密码加盐哈希供用户在合规时显式选择。旧哈希只证明长度符合原 8 码点下限。一次自动调整发布一条通知，后续放宽不会自动还原早先选项。`idconnect.refreshCode` 仍可立即换码。

被控端在真实来访证书核对后、读取本机锁定状态前检查名单。名单拒绝用 `not_allowed`，不增加验证失败计数。验证口令或等待本机确认期间的更新在接受前生效，且不结束已经进入桌面会话的连接。同账号连接沿用独立流程。

## 10. 个人线路与配置同步（阶段三）

- 个人线路出现在 `/lines` 列表里，与公共网络共用 [§ 7](#7-线路与节点控制器) 的协调循环。
- `interactive` 线路：原生层调用 `account.line.login {"line"}`，内核调用 `Login(lineID, "")`，把校验过的登录地址写入后续账号快照 `lines[].authURL`。原生层等待快照中本次申请线路出现有效地址，用系统浏览器打开。登录成功或线路停用时清除地址。
- 登录地址校验沿用 `tailnet/internal/node.ValidAuthURL` 的规则：必须属于该线路的控制服务器。个人 Headscale 可配置部署路径，反向代理仍需转发 tsnet 在源站根路径的 `/ts2021` 升级请求。
- 快照中的可选 `lines[].controlURL` 和 `lines[].credentialExpiresAt` 分别提供实际控制地址与共享密钥到期时间。按服务器校正时间，距同一线路的同一次到期七天以内时产生一条 `lineExpiring` 通知，`notices[].line` 指向线路 ID。用户可关闭提醒，已关闭的同一次提醒在重启后仍保持关闭。
- 支持 `features.relayConfigs` 时，内核在全量同步、事件游标重置和 `lines.changed` 发生后签名拉取 `/relay-configs`。维护任务独立重试此接口，并按当前登录会话发布结果。
- `relayConfigs` 为可选的完整快照数组 `[{"id", "name", "address", "accessKey", "certSHA256"}]`，缺省视为空。中继配置和接入码仅保存在登录会话内存中，退出、设备撤销或账号停用时清除。原生层把它们作为只读条目并入现有中继设置，按节点 ID 保存引用。

### 10.1 举报提交（阶段四）

- 登录且服务声明 `features.reports` 时，`report.submit {"targetNID"或"session", "reason", "note"?}` 使用当前设备签名提交，成功返回 `{"id"}`。目标、分类与说明按 04 § 8.1 校验。请求内容和返回结果中的举报 ID 不写入本地状态文件。旧服务器保留其他功能。
- 收到账号封禁登出事件或 `device_revoked` 时清除登录材料。封禁到期后重新登录；设备仍使用原本机标识。

## 11. 桥接错误码

| `code` | 含义 |
| --- | --- |
| `not_started` | 尚未调用 `account.start` |
| `invalid` | 参数不合法 |
| `no_server` | 尚未配置服务器 |
| `not_logged_in` | 需要登录 |
| `network` | 无法连接账号服务 |
| `cert_expired` | 本机设备证书已过期且无法续期 |
| `no_route` | 没有可用线路 |
| `not_found` | 目标或握手会话不存在 |
| `handshake` | 握手报文校验失败 |
| `line` | 线路节点操作失败 |
| `internal` | 内部错误 |
| 账号服务的错误码 | 原样透传，例如 `invalid_credentials`、`target_unavailable` |

`message` 始终是可直接展示的中文。

## 12. 测试

| 范围 | 做法 |
| --- | --- |
| 存储 | 加密往返、原子替换、损坏文件保留 |
| 接口客户端 | 用实现了 [04](04-server-api.md) 的假服务覆盖签名、指纹固定、时钟校正、工作量证明、重试 |
| 登录与维护 | 三种登录方式、撤销、停用、离线后恢复，时间用可注入的时钟 |
| 线路协调 | 假节点控制器覆盖入网、续期、退避、前后台、共享发布 |
| 握手 | 两个内核实例在内存里完成账号模式握手；覆盖 [03 § 9.3](03-wire-formats.md#93-主控端在发送-v2-之前的校验) 与 [§ 9.4](03-wire-formats.md#94-被控端的处理) 的每个失败分支 |
| 桥接 | 每个操作的参数校验与错误码；并发请求的响应匹配 |
| 端到端 | `server/e2e` 用真实服务端处理器 |
