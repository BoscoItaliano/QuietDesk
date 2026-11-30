# WP-23 账号内核：验证码、ID 连接与中继线路

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-23。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 完整阅读 `docs/account/06-kernel.md` 的 § 9，以及 § 5.4、§ 8、§ 11。
3. 完整阅读 `docs/account/03-wire-formats.md` 的 § 7、§ 9、§ 12.1，`docs/account/04-server-api.md` 的 § 7。
4. 阅读 `docs/account/01-requirements.md` 的 § 6 与 `docs/account/08-security.md` 的 T7 至 T10。
5. 在 `docs/account/09-work-packages.md` 确认 WP-08、WP-22 已完成。未完成则停止并说明。

## 目标

账号内核支持 ID 连接的两端：被控端的验证码与固定密码管理、锁定与更新；主控端的会话申请；`QDAX1` 验证码模式；会话心跳；平台中继票据的申领与缓存；线路计划里的中继线路。

## 范围

- 本机设置与状态（06 § 9.1）：持久化到加密状态文件；默认值按 01 § 6 的加粗项；`permission` 为 `none` 时同账号直连也被拒绝；`available` 与 `reason` 的判定。
- 验证码：三种形态的生成；更新时机（06 § 9.4）；`codeStyle` 变化立即换码。
- 固定密码：Argon2id 哈希（参数见 03 § 7），只存哈希。
- 锁定（06 § 9.3）：只有 `bad_secret` 计数；5 次后换码并锁定，时长 5 分钟乘 3 的级别次方，上限 24 小时；成功或 24 小时无失败后清零。
- 来访事件：处理 `session.incoming` 与 `session.ended`，维护 `incoming`，到期移除。
- 握手验证码模式：主控端 `V1` 的模式与目标、`V2` 的 `secret` 与 `sid`；被控端按 03 § 9.4 的步骤 4 至 8 校验，区分内核自行拒绝与交给原生层决定（`confirm` 或 `approve`），作用域为 `desktop`。阶段一里返回"不支持"的占位逻辑移除。
- 主控端申请会话：`account.routes {"nid"}`。目标属于本账号时等同按 UUID 选路；否则调用 `/sessions` 并返回 `mode` 为 `code` 的线路计划。
- 会话维护：`session.begin`、`session.end`；每 30 秒心跳；被控端在握手失败时也上报结果；被控角色的 `session.end` 触发 `afterSession` 换码。
- 中继：`relay.hostTicket`（缓存并在剩余不足 12 小时时换新，附带稳定的 `ownerKey`）、`relay.viewerTicket`、`relay.hostStatus`。在线上报带上 `relay` 与 `idConnect`。同账号线路计划在平台中继可用且目标已登记时把 `relay` 附在最后。
- 快照增加 `idConnect` 与 `incoming`，服务端 `features` 变化时同步。
- 桥接操作：06 § 9.2 全部。
- `account/` 允许新增依赖 `golang.org/x/crypto`（Argon2id）。独立的 `account/` 与 `server/` 保持 Go 1.25 并使用同一兼容版本。使用较新 Go 的 `tailnet/` 继续由自身模块选择版本。

## 不在范围内

- 原生层的任何代码、中继客户端协议（WP-24、WP-25）。
- 黑白名单与举报（WP-41）。

## 验收

- `./scripts/run-account-go-checks.sh` 通过，`go -C account test -race ./...` 通过。
- 握手测试：正确的临时验证码通过并得到 `desktop` 作用域；`verify` 的三种取值分别只接受对应凭据；`sid` 缺失、过期、主控设备不符时为 `no_session`；`permission` 为 `accountOnly` 与 `none` 时为 `not_allowed`；`confirm` 时交给原生层且拒绝为 `denied`；主控端在证书的设备 ID 与目标不符时不发送 `V2`。
- 锁定测试（注入时钟）：第 5 次失败后验证码已更换且进入锁定；锁定期内正确的验证码也被拒并带 `retryAfter`（AC-10）；第二次锁定时长为 15 分钟；成功后计数清零；固定密码在锁定期被拒。
- 更新测试：五种 `rotate` 各自的更新时机；有进行中的会话时定时更新被推迟。
- `server/e2e`：两个账号的内核经内存管道完成一次完整的 ID 连接（申请、来访事件、握手、心跳、结束、换码）；失败结果被计入主控账号；同账号目标按 ID 选路等同按 UUID；中继票据的缓存与换新。
- 日志与状态快照里检索不到固定密码明文；验证码只出现在本机快照的 `idConnect.code`。

## 交付

1. 分支 `account/wp-23-kernel-idconnect`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；逐条回答 `docs/account/08-security.md` § 8；给 WP-26 至 WP-29 的调用示例。
