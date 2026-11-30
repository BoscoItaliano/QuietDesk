# WP-08 账号内核：线路协调、选路与握手

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-08。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 完整阅读 `docs/account/06-kernel.md`，重点是 § 5.3、§ 5.4、§ 7、§ 8。
3. 完整阅读 `docs/account/03-wire-formats.md` 的 § 9，以及 `docs/account/02-architecture.md` 的 § 5 至 § 7。
4. 阅读 `docs/account/04-server-api.md` 的 § 6 与 `docs/account/08-security.md` 的 T5、T6。
5. 在 `docs/account/09-work-packages.md` 确认 WP-05、WP-07 已完成。未完成则停止并说明。

## 目标

账号内核能托管账号线路、生成线路计划，并完成 `QDAX1` 账号模式握手的主控与被控两端。

## 范围

- 节点控制器接口（06 § 7）与线路协调循环：同步线路列表、`Ensure`、入网与退避、节点上报、移除已不存在的线路、按被控状态发布或撤回共享端口、前后台处理、每设备的线路开关。
- 快照的 `lines`：`state` 与中文 `message`。`authURL` 字段保留为空，阶段三使用。
- 选路（06 § 8）：同账号目标的 `lan` 与 `line` 线路；无线路时的原因说明。
- 握手引擎（03 § 9.2 至 9.5）：两端状态机、90 秒会话超时、全部校验步骤。被控端按 06 § 5.4 区分"内核自行拒绝"与"交给原生层决定"。会话凭据的作用域与到期时间按 03 § 9.4 计算。
- 本机设置 `accountDirect`、`confirmAccountDirect` 及其对握手与在线上报的影响。
- 验证码模式在本阶段不可用：主控端发起时返回 `invalid`；被控端收到模式 `0x02` 时回 `unsupported`。
- 桥接操作：06 § 5.3 其余操作与 § 5.4 全部操作。
- 测试用的假节点控制器，放在可被 `server/e2e` 引用的位置。

## 不在范围内

- 用 tsnet 实现节点控制器（WP-09）。
- 验证码、会话牵线、中继线路（WP-23）。
- 个人线路的网页登录（WP-33）。

## 验收

- `./scripts/run-account-go-checks.sh` 通过，`go -C account test -race ./...` 通过。
- 线路测试（假节点控制器、注入时钟）：入网成功后上报节点；`NeedsLogin` 触发重新入网且遵守 60 秒间隔与失败退避；线路从列表消失后被移除；共享开启与关闭分别调用 `Share`；后台时停止全部节点，回到前台后恢复；`available` 为假时不入网并显示原因。
- 握手测试：两个内核实例在内存管道上完成账号模式握手并得到相同凭据；逐一覆盖 03 § 9.3 的四项校验失败时不发送 `V2`；逐一覆盖 03 § 9.4 的 `untrusted`、`unsupported`、`not_allowed`、`denied`；证书过期、`iss` 不符、对端在 `revoked` 中均被拒；篡改任一帧导致失败；握手会话 90 秒后被清除。
- `server/e2e`：同账号两台设备握手成功且作用域为 `full`；不同账号握手得到 `not_allowed`；关闭 `accountDirect` 后得到 `not_allowed` 且目录状态变为未共享；移除设备后其握手被拒。

## 交付

1. 分支 `account/wp-08-kernel-lines-qdax`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；握手实现相对规范的安全性说明；逐条回答 `docs/account/08-security.md` § 8。
