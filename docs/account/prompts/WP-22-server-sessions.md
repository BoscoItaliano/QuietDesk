# WP-22 服务端：中继节点、票据、会话牵线与临时互通授权

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-22。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/04-server-api.md` 的 § 4、§ 5、§ 7、§ 10，`docs/account/05-server-design.md` 的 § 3、§ 5.3、§ 7、§ 8。
3. 阅读 `docs/account/03-wire-formats.md` 的 § 12，`docs/account/08-security.md` 的 T8 至 T11、T13 与 § 4，`docs/account/01-requirements.md` 的 § 6 与 R-OPS-04。
4. 阅读 WP-05 的交付记录（策略生成器预留的授权输入、策略写入耗时）与 WP-21 的交付记录。
5. 在 `docs/account/09-work-packages.md` 确认 WP-05、WP-21 已完成。未完成则停止并说明。

## 目标

账号服务支持跨账号的 ID 连接：登记平台中继节点并签发票据，按次牵线，条件满足时在公共 Headscale 上写入并撤销临时互通授权，执行配额与失败计数。

## 范围

- 迁移：`relay_nodes`、`sessions`、`hs_grants`（05 § 3）。
- `internal/relay`：节点的增删改查（服务层，页面在 WP-30）；归属节点选择（05 § 7）；用当前票据私钥签发 `host` 与 `viewer` 票据；每 60 秒用自签票据向节点发 `info` 检查健康与 `ticket` 能力。中继的消息分帧可通过 `replace` 引用零依赖的 `quietdesk/relay` 包，或按 `docs/relay-protocol.md` 最小实现，二选一并在记录里说明。
- `internal/sessions`：按 05 § 8 的处理顺序实现申请、心跳、结束、清理协程与启动时的清理。
  - 临时互通授权：复用 WP-05 的策略生成器与"等待生效"接口。等待超时即删除授权，不提供该线路。
  - 目标不可连接的各种情况统一返回 `target_unavailable`；同账号返回 `not_allowed`。
  - 事件 `session.incoming` 与 `session.ended`。
- 接口（04 § 7）：`POST /sessions`、`/sessions/{id}/heartbeat`、`/sessions/{id}/end`、`POST /relay/tickets` 的三种请求。
- 服务信息的 `features.platformRelay` 与 `features.idConnect` 由设置和节点可用性决定。目录与在线上报里的 `relay`、`idConnect` 字段开始参与判断。
- 账号权限 `idConnectOut`、`idConnectIn` 生效。
- 配额与失败计数（04 § 10、08 § 4）：每账号每小时、每账号对同一目标每小时、每账号并发；被控端上报的 `bad_secret` 计入主控账号，24 小时累计 10 次后自动暂停其发起 ID 连接 24 小时并写审计；同一目标 1 小时内被 3 个以上账号触发 `bad_secret` 时写一条审计标记。
- 审计：会话的创建、结果、时长、线路。
- 扩展 `scripts/run-account-headscale-checks.sh`，增加 `--grants`：真实 Headscale 上两个账号的设备默认互不可达；申请会话后在限定时间内可达；结束会话后再次不可达。记录从申请到可达的耗时。

## 不在范围内

- 内核与客户端（WP-23 起）。
- 网页（WP-30）。
- 中继限速与用量（WP-39）。

## 验收

- `./scripts/run-account-go-checks.sh` 通过，`go -C server test -race ./...` 通过。
- 接口测试覆盖 04 § 7 每个接口的成功路径与特有错误，以及：目标不存在、离线、未共享、不接受、目标账号无权这五种情况的响应体完全相同；`routes` 的顺序与出现条件；没有任何线路时 `no_route` 且不留下会话；会话在首个心跳前过期、心跳超时后结束并撤销授权；任一端 `end` 后另一端收到 `session.ended`；`viewer` 票据只在会话存续且请求方为主控端时可申领；同账号 `viewer` 票据只对本账号设备签发。
- 授权测试（假 Headscale、注入时钟）：授权只在双方同实例且实例允许时创建；达到 `max_active_grants` 后不再创建；策略写入等待超时后授权被删除；服务重启后过期授权被清理且策略被重写。
- 配额与计数测试：三种配额各自触发 `quota_exceeded`；失败累计后自动暂停并在到期后恢复。
- `./scripts/run-account-headscale-checks.sh --grants` 通过（AC-08 的服务端部分）。取不到 Headscale 时列为未验证项。

## 交付

1. 分支 `account/wp-22-server-sessions`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；临时互通授权的实测生效耗时；逐条回答 `docs/account/08-security.md` § 8。
