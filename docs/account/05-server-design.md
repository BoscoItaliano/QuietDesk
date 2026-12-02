# 05 账号服务设计

[返回索引](README.md) · [服务端接口](04-server-api.md) · [安全](08-security.md) · [工作包](09-work-packages.md)

本文描述 `server/` 的内部设计。对外接口以 [04-server-api.md](04-server-api.md) 为准。模块划分和表结构是建议基线，实施时可在不改变对外行为的前提下调整，调整后更新本文。

## 1. 运行形态

- 单个 Go 程序 `quietdesk-server`，数据放在 `--data-dir`：SQLite 数据库 `quietdesk.db`（WAL 模式）和日志。
- 对外只有一个 HTTPS 端口，同时提供 `/api/v1` 与网页。两种部署方式：
  - 直接提供 TLS：`--tls-cert`、`--tls-key`。
  - 位于反向代理之后：`--behind-proxy`，只监听回环或内网地址。仅当直接对端是回环或匹配 `--trusted-proxy <CIDR>`（可重复）时，取 `X-Forwarded-For` 最右侧的地址。代理必须用实际连接的来源 IP 追加或覆盖该值。
- 主密钥由 `--master-key-file` 指定，文件内为 64 位 hex，权限须为 0600。缺失时拒绝启动。
- `--public-url` 是设备和浏览器访问的默认地址。首次向导及服务设置可保存对外地址，供服务发现、登录链接和网页链接使用。使用需要固定的叶证书时，通过 `--public-cert-sha256` 将指纹附在登录链接中。

子命令：

| 命令 | 用途 |
| --- | --- |
| `quietdesk-server serve` | 运行服务 |
| `quietdesk-server init` | 初始化数据目录，生成 `serverID` 与两把签名密钥 |
| `quietdesk-server admin create --username <名> --password-stdin` | 在无法使用网页向导时创建超级管理员 |
| `quietdesk-server admin reset-password --username <名> --password-stdin` | 应急重置密码 |
| `quietdesk-server keys list` / `keys rotate --kind cert\|ticket` | 查看与轮换签名密钥 |
| `quietdesk-server backup --out <文件>` | 生成一致的 SQLite 在线备份 |
| `quietdesk-server restore --in <文件>` | 停机校验并恢复账号数据库 |
| `quietdesk-server keys rewrap --new-master-key-file <文件>` | 停机重加密已有密文 |
| `quietdesk-server version` | 输出版本 |

## 2. 模块

| 包 | 职责 |
| --- | --- |
| `internal/config` | 命令行与环境变量；运行期设置的读写（存于 `settings` 表） |
| `internal/store` | SQLite 连接、内嵌迁移、事务辅助 |
| `internal/secret` | 用主密钥做 AES-256-GCM 加解密。密文带版本字节 |
| `internal/keys` | 证书与票据签名密钥的生成、加载、轮换 |
| `internal/httpx` | 路由、JSON 错误、请求体上限、来源 IP、访问日志、恢复中间件 |
| `internal/ratelimit` | 内存令牌桶与失败计数，键为 IP、账号、设备 |
| `internal/auth` | 密码哈希、TOTP、工作量证明、请求签名校验中间件、设备码与登录链接 |
| `internal/accounts` | 账号、邀请码、邮箱验证与找回密码 |
| `internal/devices` | 设备登记、设备 ID 分配、证书签发、撤销 |
| `internal/presence` | 在线状态的内存表与目录生成 |
| `internal/events` | 事件表与长轮询 |
| `internal/headscale` | Headscale 接口客户端 |
| `internal/lines` | 公共网络实例池、账号分配、入网密钥、策略生成与写入、个人线路（阶段三） |
| `internal/relay` | 平台中继节点与票据签发（阶段二） |
| `internal/sessions` | 会话牵线、临时互通授权、心跳（阶段二） |
| `internal/audit` | 审计写入与查询 |
| `internal/mail` | SMTP 发送。未配置时只记录邮件用途和服务状态，并在后台显示"未配置邮件服务" |
| `internal/web` | 管理后台与个人中心的处理器、会话、CSRF |
| `web/` | `html/template` 模板与静态资源，用 `embed` 打进程序 |

## 3. 数据表

所有时间为 Unix 秒。标注"密"的列存主密钥加密后的密文。

| 表 | 主要列 |
| --- | --- |
| `meta` | `key`、`value`。保存结构版本与 `serverID` |
| `settings` | `key`、`value_json`。注册方式、邮件服务、证书有效期、限流、最低客户端版本等 |
| `signing_keys` | `kid`、`kind`（`cert` / `ticket`）、`public`、`private`（密）、`created_at`、`retired_at`、`valid_through`（已签发凭据最迟验证时间） |
| `accounts` | `id`、`username`（唯一）、`email`（唯一，可空）、`email_verified`、`email_required`、`display_name`、`password_hash`、`role`、`status`、`totp_secret`（密，可空）、`totp_enabled`、`totp_last_step`、`auth_generation`、`recovery_codes`（哈希）、`max_devices`（可空）、`perms_json`、`created_at`、`updated_at`、`last_login_at` |
| `email_codes` | `id`、`email`、`purpose`（`verify` / `reset`）、`code_hash`（密）、`attempts`、`expires_at` |
| `invites` | `code`（哈希）、`created_by`、`max_uses`、`used`、`expires_at`、`note` |
| `devices` | `uuid`、`account_id`、`nid`（唯一）、`name`、`platform`、`model`、`app_version`、`os_version`、`sign_pub`、`caps_json`、`status`（`active` / `revoked`）、`created_at`、`last_seen_at`、`last_ip`、`revoked_at` |
| `enroll_tokens` | `token_hash`、`account_id`、`created_by`、`expires_at`、`used_at` |
| `device_codes` | `user_code`（哈希）、`poll_token_hash`、`device_json`、`sign_pub`、`status`、`account_id`（可空）、`ip`、`created_at`、`expires_at` |
| `web_links` | `token_hash`、`account_id`、`expires_at`、`used_at` |
| `web_sessions` | `id_hash`、`account_id`、`csrf`、`created_at`、`expires_at`、`ip`、`user_agent` |
| `events` | `seq`（自增）、`account_id`、`device_uuid`（可空，空表示账号下全部设备）、`type`、`data_json`、`created_at` |
| `hs_instances` | `id`、`name`、`control_url`、`management_url`（可空，仅管理员）、`api_key`（密）、`api_key_expires_at`（可空）、`max_accounts`、`max_nodes`、`isolation`、`grants_enabled`、`max_active_grants`、`enabled`、`health_json` |
| `account_hs` | `account_id`、`instance_id`、`hs_user_id`、`hs_user_name` |
| `device_nodes` | `device_uuid`、`line_id`、`account_id`、`hs_instance_id`（公共线路）、`ip`、`hostname`、`hs_node_id`（可空）、`verified`、`updated_at` |
| `hs_cleanup` | `instance_id`、`user_id`、`user_name`、`hostname`、`account_id`、`device_uuid`。持久记录待删除的公共节点或用户 |
| `hs_issued_keys` | `instance_id`、`key_id`、`device_uuid`、`account_id`、`expires_at`、`revoke`。仅保存可撤销的上游记录 ID |
| `account_lines`（阶段三） | `id`、`account_id`、`kind`、`name`、`control_url`、`enrollment`、`secret`（密，可空）、`secret_expires_at`（可空）、`priority`、`enabled`、`revision` |
| `relay_nodes`（阶段二） | `id`、`name`、`address`、`cert_sha256`（可空）、`region`、`enabled`、`health_json` |
| `sessions`（阶段二） | `id`、双方的设备 UUID、账号 ID、9 位设备 ID 与登记代次；获发的公共线路和中继节点、使用的线路类型、状态、结果、结束方、验证失败时间、各会话时间戳与截止时间 |
| `hs_grants`（阶段二） | `id`（会话 ID）、`instance_id`、`src_ip`、`dst_ip`、`dst_port`、`expires_at` |
| `session_attempts`、`session_blocks`（阶段二） | 配额窗口内的主控账号、设备、来源 IP、目标设备 ID 和请求时间；自动暂停的账号及截止时间 |
| `account_relay_configs`（阶段三） | `id`、`account_id`、`name`、`address`、`access_key`（密）、`cert_sha256`（可空） |
| `device_bans`（阶段四） | 设备 UUID、原所属账号、公钥、创建时间；全局按 UUID 或公钥匹配 |
| `account_bans`（阶段四） | 账号、原因、可选到期时间、封禁前停用状态、创建时间 |
| `ip_blocks`、`email_domain_blocks`（阶段四） | 规范化 IP 网段、地址范围、可选到期时间；规范化邮箱域名 |
| `reports`、`report_usage`（阶段四） | 举报人及对端标识、关联会话、分类、加密说明、处理状态、时间；独立每日配额记录 |
| `audit` | `id`、`at`、`actor_kind`、`actor_id`、`action`、`target`、`ip`、`detail_json` |

- 在线状态保存在内存里，只把 `last_seen_at` 和 `last_ip` 定期写回 `devices`。服务重启后设备在下一次上报时恢复在线。
- `perms_json` 的键：`platformNetwork`、`personalLines`、`idConnectOut`、`idConnectIn`，默认全为真。
- 每个账号最多保存 8 个不同地址的自托管中继。账号主密钥加密接入码，并把账号和节点 ID 绑定到密文。个人中心只显示节点元数据。同一地址编辑时可保留原接入码，更换地址时需填写接入码。同步由账号的 `personalLines` 权限控制，个人组网的全局开关独立。
- 会话的双方 UUID、账号 ID 与登记代次用于拦截撤销、重新登记或账号切换后的旧请求。9 位设备 ID 支持在设备删除后按设备查找保留期内的记录。会话只保留线路类型和节点 ID，票据、验证秘密、TLS 凭据不落入记录或审计。
- 账号的 `role` 取 `user`、`admin`、`superadmin`；`status` 取 `active`、`disabled`、`pending`（待验证邮箱）。

## 4. 认证实现要点

- **密码。** Argon2id，内存 64 MiB、迭代 2、并行度 1、盐 16 字节、输出 32 字节。参数编码进哈希串，便于以后调整。
- **TOTP。** RFC 6238，SHA-1、6 位、30 秒，允许前后各一个时间步。同一时间步的验证码只能用一次。恢复码 10 个，每个 10 位字母数字，只存哈希，用后作废。
- **请求签名中间件。** 读取并缓存请求体，按 [03 § 4](03-wire-formats.md#4-请求签名) 校验。已通过入口校验和限流的请求在 SQLite 保存设备标识与随机数组合的 SHA-256 摘要和 300 秒有效期，引导与已登记请求共用这项持久去重约束。两类请求仍各有独立的内存容量。服务正常重启后继续拒绝有效期内的重复请求。通过后把设备与账号放进请求上下文。
- **设备 ID 分配。** 在 100000000 至 999999999 之间取随机数，以唯一约束重试，最多 20 次。
- **改密与重置。** 更新密码哈希后撤销账号下全部设备和网页会话，推送 `account.signedOut`。
- **账号禁用。** 禁用后设备接口返回 `account_disabled`，内核保留本机数据但进入"账号已停用"状态。重新启用后恢复。

### 阶段四的账号安全

- 强制两步验证取 `off`、`admins` 或 `all`，默认关闭。管理员范围包含管理员和超级管理员。受策略约束且尚未启用两步验证的设备登录不签发证书。网页会话只可进入两步验证启用流程及登出，设置设备提交有效动态码后恢复当前网页会话的原有权限，事务内撤销该账号的其他网页会话。
- 新设备批准为账号级开关，默认关闭。申请的设备公钥和登记信息与当前授权代次绑定，轮询令牌只保存 SHA-256 摘要。状态取 `pending`、`approved`、`denied`。有效期 15 分钟，由签名设备或网页确认。设备码的原有确认也满足这项授权。证书签发、登记和消费批准使用同一事务。只有其他已登记活动设备存在时才强制批准。
- 新设备的成功登记在事务提交后发送提醒邮件。要求已配置发送服务、已验证邮箱且用户未关闭提醒。邮件含设备名称、平台、时间及来源 IP。邮件失败不改变已完成的登记结果。
- `/me/security` 支持管理两步验证、登录提醒、新设备批准和本账号网页会话。网页会话显示创建时间、最近活动、来源 IP、浏览器及本次会话标识，可逐项或全部撤销。网页管理动作沿用会话、CSRF 和审计。

## 5. 公共网络池

### 5.1 实例与分配

- 管理员可登记多个 Headscale 实例。每个实例有 `max_accounts` 和 `max_nodes`。
- 账号首次请求公共网络入网时，在已启用、健康、接收新分配且账号数与节点数均有余量的实例中选账号数最少的。没有可选实例时线路的 `available` 为假、`reason` 为 `capacity`。
- 分配后在该实例创建 Headscale 用户，用户名 `qd-` 加账号 ID 的前 12 位 hex。分配关系写入 `account_hs`，由超级管理员显式操作方可迁移。
- 「停止分配」独立于启用开关，保留已有账号的入网和连接，排除新分配与迁移目的地。运营概览按已分配及迁移预留的账号数，以及健康检查返回的节点数显示 80% 容量告警。

### 5.2 Headscale 接口

Headscale 须为 v0.29.8 或更新版本，并使用 `policy.mode: database`。v0.29.8 的文档在 `/swagger`，机器可读规范在 `/swagger/v1/openapiv2.json`。

| 用途 | 接口 |
| --- | --- |
| 版本 | `GET /version` |
| 创建、查询、删除用户 | `POST /api/v1/user`、`GET /api/v1/user?name=<用户名>`、`DELETE /api/v1/user/{id}`。用户 ID 为十进制字符串 |
| 签发预授权密钥 | `POST /api/v1/preauthkey`，`user` 为用户数字 ID 的字符串，`reusable` 和 `ephemeral` 为假，`expiration` 为 10 分钟后（RFC 3339）。响应为 `preAuthKey` 对象 |
| 列出、删除节点 | `GET /api/v1/node?user=<用户名>`、`DELETE /api/v1/node/{id}`。原始主机名为 `name`，地址为 `ipAddresses` |
| 读取、写入策略 | `GET /api/v1/policy`、`PUT /api/v1/policy`，请求与响应的 `policy` 字段为策略文本字符串 |

- 管理接口使用 Bearer API Key，超时 10 秒，不跟随重定向。可配置独立的管理员管理地址，默认使用公开控制地址。设备只获取公开控制地址。
- 接入实例时自检：版本达标；API Key 可用；实际写入策略并核对读回内容。新数据库首次读策略可能返回尚未配置的错误。任何一项失败都不保存，并给出具体原因。
- 账号服务独占该实例的策略文档。接入时如果实例已有非本服务生成的策略，要求管理员确认覆盖。

### 5.3 策略生成

每个实例一份策略，由账号服务整体生成并写入。

```jsonc
{
  "acls": [
    // 隔离规则。explicit 方式：每个已分配的账号一条
    {"action": "accept", "src": ["qd-0123456789ab@"], "dst": ["qd-0123456789ab@:*"]},
    // 临时互通授权（阶段二）：每条授权一条
    {"action": "accept", "src": ["100.64.0.5"], "dst": ["100.64.0.9:5908"]}
  ]
}
```

- `isolation` 为 `explicit`（默认）时按上例逐账号生成。为 `autogroup_self` 时隔离规则只有一条 `{"action": "accept", "src": ["autogroup:member"], "dst": ["autogroup:self:*"]}`，已有账号时，账号数量变化不触发写入。首次分配和最后一个账号移除时切换空策略。
- 规则按账号用户名、再按授权 ID 排序，保证相同输入生成相同文档。内容未变化时不写入。
- 每个实例一个写入协程，合并 500 毫秒内的变更后整体写入。失败按 1、2、4 秒退避重试并记录到健康状态。
- 写入方提供"等待某一版本生效"的接口，供会话牵线使用，等待上限 3 秒，以 Headscale 接受并读回该文档为准。并发写入合并后，会话只在已读回文档仍包含本次授权时下发线路。节点收到并应用规则须在 WP-09 验证。
- 写入前持久记录待写入文档的哈希。若当前读回的是上次待写入文档，在准备下一版本时同步确认其哈希。重启后识别已确认文档及已记录的待写入文档，以便清理过期授权。未知文档仍要求管理员确认。
- 没有任何账号时写入一份 `acls` 为空数组的策略，即全部拒绝。

### 5.4 节点核实与清理

- 公共网络节点的主机名固定为 `qd-<设备 ID>`。设备调用 `/lines/platform/node` 时，账号服务在该账号的 Headscale 用户下查找这个主机名，以 Headscale 返回的地址为准写入 `device_nodes`，同时记录核实所属账号和实例。目录只发布仍匹配的归属。
- 设备被撤销、删除或切换账号时，立即移除其目录地址并持久排队清理旧节点和仍有效的入网密钥。账号被删除时清理该账号的节点与用户，并重新生成策略。
- 每 10 分钟对账一次：实例上存在但 `device_nodes` 里没有、且属于 `qd-` 用户的节点记为孤儿，在后台列出，由管理员清理。

### 5.5 健康检查

每 60 秒检查每个实例的版本、接口可达性和节点数，结果写入 `health_json`。连续 3 次失败标记为不健康，此时不再向它分配新账号，已分配账号的线路 `reason` 为 `unhealthy`。

### 5.6 排空、迁移和回滚

- 超级管理员在「公共网络」选择来源、目标及一个已分配账号，也可迁移来源上的全部账号。目标须符合新分配条件，并使用不同的规范化客户端控制地址。批量迁移依次处理并报告各账号结果。
- 为账号在目标实例预备用户及隔离策略后，事务内切换分配、撤销旧实例上涉及该账号的临时互通授权，清除旧目录地址并发布 `lines.changed` 和 `directory.changed`。其他账号线路继续按各自状态使用。
- 通过来源管理 API 核对旧节点的归属，同时保留仍有有效入网密钥的设备。记录新旧实例和账号用户、设备归属、开始时间及 30 天清理期限。设备更换控制地址后在目标重新入网。已核实的目标节点使对应旧节点进入持久清理队列，尚未迁移的离线设备保留旧节点至上线迁移或期限届满。旧实例的同账号隔离规则保留至旧用户进入清理队列。迁移期间共享连接仍可用其他已就绪的线路。
- 「公共网络」显示待迁移设备数、核实进度及清理期限。尚有旧节点待迁移时可回滚，恢复原分配并撤销目标实例上的临时授权。已在原实例被清理的节点跟随账号线路重新入网。设备撤销、更换所属账号或删除账号时，新旧实例上相应节点、仍有效的入网密钥及应删除的旧用户均进入持久清理队列。

## 6. 个人线路（阶段三）

| `kind` | `enrollment` | 保存的凭据 | `enroll` 的处理 |
| --- | --- | --- | --- |
| `headscale` | `managed` | API Key、用户名 | 调用户的 Headscale 签一次性预授权密钥 |
| `headscale` | `shared_key` | 可复用的预授权密钥、到期时间 | 原样返回 |
| `headscale` | `interactive` | 无 | 返回 `{"mode": "interactive"}` |
| `tailscale` | `managed` | OAuth 客户端 ID、密钥、标签列表 | 用客户端凭据换访问令牌，再调 `POST /api/v2/tailnet/-/keys` 签一次性、预授权、带标签、10 分钟有效的密钥 |
| `tailscale` | `shared_key` | 预授权密钥、到期时间 | 原样返回 |
| `tailscale` | `interactive` | 无 | 返回 `{"mode": "interactive"}` |

- 官方 Tailscale 固定访问 `https://api.tailscale.com`。令牌请求为 `POST /api/v2/oauth/token`，表单含 `grant_type=client_credentials`、`client_id`、`client_secret` 和 `scope=auth_keys`。给 OAuth 客户端授予 `auth_keys` 权限与所需标签。签发请求使用 Bearer 令牌和 `POST /api/v2/tailnet/-/keys`，JSON 包含 `expirySeconds: 600` 及 `capabilities.devices.create` 的 `reusable: false`、`ephemeral: false`、`preauthorized: true`、`tags`。试签后以 `DELETE /api/v2/tailnet/-/keys/{id}` 作废密钥。API 用秒指定有效期，后台手工建钥的 1 至 90 天是另一入口的限制。[Tailscale OAuth](https://tailscale.com/docs/features/oauth-clients) · [Tailscale API](https://api.tailscale.com/api/v2)
- 全局功能开关默认关闭。开启后账号权限默认允许，管理员可以按账号关闭。每次线路变更递增记录版本并通知账号下的设备。控制地址或启停改变时清除已上报的个人线路地址。更新、停用或删除期间完成的旧签发不下发给设备。
- 访问用户提供的 Headscale 地址必须经过 [08 § 5](08-security.md#5-服务端出站请求) 的出站校验。
- 共享预授权密钥的到期时间由用户填写。到期前 7 天在个人中心和应用的线路卡片上提醒。到期后停用该线路的接入和目录地址。
- 保存 `managed` 凭据前先试签一把密钥并立即作废，确认凭据可用。

## 7. 平台中继与票据（阶段二）

- 管理员登记中继节点：名称、`tls://` 地址、证书指纹（可空）、区域、启停。后台显示节点应使用的启动参数与票据公钥文件内容。
- 设备的归属节点：v1 取已启用、健康且支持票据的节点中 ID 最小的一个。设备仍在另一符合条件的节点在线登记时，可在该节点签发访问它的票据。阶段四可按区域或延迟选择。
- 票据由 `internal/relay` 用当前票据私钥签发，格式见 [03 § 12](03-wire-formats.md#12-中继票据-qdt1-与中继协议扩展)。
- 健康检查：每 60 秒用自签的 `viewer` 票据向节点发 `info`，最多同时检查 8 个节点，记录版本与能力。节点不具备 `ticket` 能力时标记为不可用。固定指纹的连接仍校验主机名、有效期和 TLS 服务器证书用途。
- `platformRelay` 在平台中继启用且有可用节点时公开。ID 连接启用且有可用中继或支持互通授权的健康公共 Headscale 实例时，公开 `idConnect`。

### 7.1 票据限速与用量配额（阶段四）

- 全局默认限速与每日中转字节上限均为 0，表示不限。每账号可分别覆盖。留空继承全局值，填写 0 为明确不限。全局设置沿用 `settings`，覆盖值、上报随机数和用量计数存于数据库。
- 新登记的中继生成 32 字节独立用量密钥，保存后在后台显示一次。已登记的旧节点可明确补领一次。普通读取只显示配置状态。密文存于 `relay_nodes.usage_key_ciphertext`，用主密钥加密，关联数据为 `quietdesk relay usage key v1\x00` 后接节点 ID。
- 签发给主控的用量标识与签发时的账号、持票设备、目标设备和节点一起写入签发记录。禁用节点阻止签发新票据，已知节点仍可结算存续电路和历史上报。节点删除后其密钥不能再鉴权，历史汇总仍保留。账号删除时清除其明细和账号汇总。保留不关联账号的节点汇总，以及应答延迟上报所需的去标识签发回执。其他账号作为主控方的用量继续计入，相关目标身份从记录中清除。
- 用量服务按 [03 § 12.4](03-wire-formats.md#124-中继限速与用量上报阶段四) 接收并累加 UTC 日增量。账号上限以已接收的 TCP 和 UDP 字节之和判断。上报间隔、网络故障和仍在转发的既有连接会使实际用量超过上限。此处是新票据准入配额。后台显示节点当日用量与账号近 30 天用量，个人中心显示本账号当日用量和上限。

## 8. 会话牵线（阶段二）

申请会话的处理顺序：

1. 校验请求方账号的 `idConnectOut` 权限与配额。
2. 查找目标设备。要求：未撤销、在线、正在共享、`idConnect.accept` 为真、所属账号 `idConnectIn` 为真、与请求方不同账号。任何一项不满足都返回 `target_unavailable`，同账号返回 `not_allowed`。
3. 生成会话，状态 `offered`，120 秒内有效。
4. 准备线路：
   - **临时互通授权。** 条件：双方的公共网络节点已核实且在同一实例；实例 `grants_enabled`；该实例的有效授权数小于 `max_active_grants`。满足时插入 `hs_grants`，触发策略写入并等待生效。等待超时则删除授权，不提供这条线路。
   - **平台中继。** 条件：存在可用节点，目标设备上报已在该节点登记。满足时签发 `viewer` 票据。
5. 没有任何线路时删除会话，返回 `no_route`。
6. 向被控设备推送 `session.incoming`，把会话与线路返回请求方。

生命周期：

- 收到任一端的心跳后状态变为 `active`，并把对应授权的到期时间延到 90 秒后。
- 清理协程每 5 秒运行一次：结束过期与心跳超时的会话，删除到期的授权并触发策略写入，推送 `session.ended`。
- 任一端调用 `end` 立即结束。`result` 写入审计，并按 [08 § 4](08-security.md#4-滥用防护) 计入主控账号的失败计数。
- 主控先结束时，被控端可以在原截止时间前补报一次 `bad_secret`。失败以被控端签名的上报为准，补报不更新终止结果或线路。
- 服务启动时先清理全部已过期的授权，再对每个实例重新生成一次策略。

## 9. 管理后台与个人中心

服务端渲染，`html/template` 加少量原生 JavaScript，不使用前端构建工具。界面语言为中文。

**会话与安全**

- 登录后签发随机会话 ID，Cookie 为 `HttpOnly`、`Secure`、`SameSite=Lax`，库里只存哈希。空闲 12 小时或绝对 7 天后失效。
- 所有会改变状态的请求用 POST 并校验 CSRF 令牌。一次性登录链接的 GET 返回同源表单，浏览器发送 POST 消费令牌并建立会话。
- 响应头包含 `Content-Security-Policy`（只允许同源脚本与样式）、`X-Frame-Options: DENY`、`Referrer-Policy: no-referrer`。
- 工作量证明在浏览器里用 Web Crypto 计算。

**页面**

| 路径 | 内容 | 阶段 |
| --- | --- | --- |
| `/setup` | 首次启动向导。仅在没有超级管理员时可访问 | 一 |
| `/login`、`/register`、`/verify`、`/forgot`、`/reset` | 登录、注册、邮箱验证、找回密码 | 一 |
| `/link/{token}` | 应用内"网页管理"入口的一次性登录 | 一 |
| `/me` | 概览：账号信息、设备数、线路状态 | 一 |
| `/me/devices` | 我的设备：改名、移除 | 一 |
| `/me/enroll` | 生成登录链接二维码；输入设备码并确认 | 一 |
| `/me/security` | 修改密码、开启或关闭两步验证、恢复码 | 一 |
| `/me/sessions` | 我的连接记录 | 二 |
| `/me/lines` | 个人线路与自托管中继配置 | 三 |
| `/admin` | 概览：在线设备、今日登录、公共网络与中继健康 | 一 |
| `/admin/accounts`、`/admin/accounts/{id}` | 账号列表、创建、禁用、删除、重置密码、角色、设备上限、权限开关 | 一 |
| `/admin/devices` | 设备检索、强制下线、移除 | 一 |
| `/admin/networks` | 公共 Headscale 实例：接入、自检、容量、隔离方式、健康、孤儿节点 | 一 |
| `/admin/invites` | 邀请码 | 一 |
| `/admin/settings` | 注册方式、邮件服务、证书有效期、限流、最低客户端版本 | 一 |
| `/admin/audit` | 审计检索与导出 | 一 |
| `/admin/relays` | 平台中继节点 | 二 |
| `/admin/sessions` | 连接记录与进行中的会话 | 二 |
| `/admin/abuse` | 封禁、IP 黑名单、举报、异常账号 | 四 |

权限：`user` 只能访问 `/me`。`admin` 可访问 `/admin`，但不能管理管理员账号，也不能修改公共网络、中继和系统设置。`superadmin` 无限制。

管理员可查看连接历史。普通管理员只可结束双方均无管理员角色的进行中会话。管理端主动结束使用现有的 `denied` 结果，并在历史记录中标明管理员结束。解除自动暂停只清除当前暂停，已计入的被控端失败报告继续按原窗口保留。

二维码用 `rsc.io/qr` 在服务端生成 PNG 并以内联数据嵌入页面。

### 9.1 滥用控制（阶段四）

- 纪律性账号封禁复用停用状态，并在同一事务内增加认证代次、撤销已登记设备、失效网页登录及登记凭据、发布登出事件。公共线路节点及入网密钥沿用持久化撤销清理队列。旧的状态停用可单独使用。到期恢复认证资格，之前的会话保持撤销。
- 设备封禁与撤销一起提交。设备封禁保留记录直到解除，即使账号被删除。IP 范围记录支持 IPv4 和 IPv6。所有浏览器处置使用已认证会话、CSRF 和角色校验，普通管理员可处置普通账号的举报。
- 举报说明用主密钥加密，以举报 UUID 作为附加认证数据。账号删除时移除涉及该账号的举报；举报配额独立保存至窗口结束。队列处置及封禁审计只含必要标识、动作及时间。举报正文只在授权的处理页读取。
- 工作量证明按用途配置，旧设置的统一难度作为缺省。首次部署的默认难度仍为 18 位，取值范围为 8–26。

## 10. 邮件

- SMTP 使用 STARTTLS 或显式启用隐式 TLS。后台保存的 SMTP 密码在数据库中加密。未保存后台配置时，可以通过 `--smtp-host`、`--smtp-port`、`--smtp-from`、`--smtp-username`、`--smtp-password-file` 与 `--smtp-implicit-tls` 配置。
- 验证邮件与重置邮件各含一个 6 位数字码，10 分钟内有效，最多试 5 次。
- 找回密码请求排队处理，响应与邮箱存在性和 SMTP 结果无关。邮件失败日志只记录用途。
- 新设备登录提醒邮件属于阶段四。
- 未配置邮件服务时，`open` 与 `invite` 注册方式不可选，后台明确提示。

## 11. 部署

`server/deploy/` 提供：

| 文件 | 内容 |
| --- | --- |
| `Dockerfile` | 多阶段构建，`CGO_ENABLED=0`，以非 root 用户运行，带健康检查 |
| `compose.yaml` | `quietdesk-server` 与 `headscale`（固定镜像版本）两个服务，各自的数据卷。Headscale 的 API 只在内部网络可达 |
| `headscale/config.yaml` | Headscale 配置模板：`policy.mode: database`，启用内置 DERP |
| `deploy.sh` | 生成主密钥、初始化数据目录、创建 Headscale API Key 并写入账号服务、等待健康检查 |
| `server/README.md` | 部署、升级、备份、恢复、证书、反向代理示例 |

- 部署脚本用本地 `networks status` 与 `networks ensure` 接入公共网络。命令需打开数据库和主密钥，通过标准输入读取新实例的管理密钥，沿用已有实例。首次管理员仍由网页向导创建。
- 备份对象：账号数据目录、主密钥文件以及 Headscale 数据目录。丢失主密钥等于丢失全部加密配置与签名私钥。
- 升级：迁移内嵌在程序里，启动时自动执行。迁移前把数据库复制为带时间戳的备份。
- 构建脚本 `scripts/build-server.sh` 产出 linux amd64 与 arm64 的程序到 `outputs/server/`。

### 11.1 在线备份、停机恢复和主密钥更换

- `backup --out <文件>` 用 SQLite 一致性快照保存账号数据库，以私有权限写入新文件。原 SQLite 库和服务可以继续工作。独立保管备份及其对应的主密钥。完整部署恢复另需账号 TLS 文件、Headscale 数据和可选中继数据。
- `restore --in <文件>` 需要与账号服务使用相同的数据目录及对应的 `--master-key-file`。运行中的服务与在线操作均持有共享锁，恢复和重加密需取得排他锁。恢复先校验快照版本、完整性和主密钥，然后在临时副本中撤销快照内的组织管理令牌，再原子替换数据库。普通重启不会触发恢复时的撤销。重签发与开放服务的步骤见[备份和恢复命令](../../server/README.md#在线数据库备份和停机恢复)。
- `keys rewrap --new-master-key-file <文件>` 使用当前主密钥读取原密文，在同一个数据库事务中以新密钥重加密。新旧密钥文件均由管理员保留。操作中断后可用原参数重跑，成功后用新文件启动，并生成新的备份。旧数据库备份配合当时的旧密钥恢复。

### 11.2 指标、数据留存与删除

- `GET /metrics` 输出 Prometheus 文本。直连 HTTPS 的回环请求可访问。其他请求及反向代理模式均需用 `Authorization: Bearer <令牌>` 提交配置的令牌，部署时以 `--metrics-token-file` 指定权限 0600 的令牌文件。请求计数只用已注册接口名和状态标签，节点健康只用后台配置的节点 ID。
- 运营概览显示最新数据清理时间与各项删除条数。审计与连接记录默认保留 90 天，连接记录未单独设置时沿用审计天数。事件默认保留 24 小时，清理时保留重同步所需的游标水位。已失效或用尽的令牌默认再保留 24 小时，保留设置不改变认证有效期、会话限额或重放防护窗口。
- 请求防重放记录使用固定的 300 秒窗口，保留任务按其自身过期时间清理。
- 删除账号时停止其活动会话，撤销可用的临时网络授权，删除设备、验证凭据、个人线路和同步中继配置，并在所有相关公共网络实例持久排队删除账号资源。已结束的连接记录保留规范允许的对端设备元数据直至其保留期结束。设备和来源限流继续使用当前窗口内去除账号归属的申请计数。

### 11.3 Linux 程序发行包

- `scripts/package-server.py` 验证并归档两架构 Linux 可执行文件、部署文件、许可证和清单，生成账号服务专用的版本化 SHA-256 校验表。现有发布工作流在草稿发布前添加账号归档与校验表。

## 12. 测试策略

| 层 | 做法 |
| --- | --- |
| 单元 | 每个包的行为测试。时间通过可注入的时钟控制 |
| 接口 | `httptest` 起服务，用 `account/wire` 签名的测试客户端调用，覆盖成功路径与每个特有错误 |
| Headscale | 默认用实现了所需接口的假服务。`scripts/run-account-headscale-checks.sh` 下载固定版本的 Headscale 程序到 `work/`（核对 SHA-256），对真实实例验证用户、密钥、策略写入与隔离 |
| 端到端 | `server/e2e` 用真实账号内核连真实处理器，覆盖登录三方式、目录、事件、撤销 |
| 网页 | 处理器测试覆盖登录、CSRF、角色越权。不做浏览器自动化 |
| 部署 | `scripts/check-server-docker.py` 起 Compose 环境，检查健康与初始化流程 |
