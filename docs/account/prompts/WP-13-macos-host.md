# WP-13 macOS：被控接入

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-13。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/07-clients.md` 的 § 1、§ 3、§ 8，`docs/account/02-architecture.md` 的 § 7、§ 8.2、§ 8.4，`docs/account/03-wire-formats.md` 的 § 9.4、§ 10、§ 11。
3. 阅读 `docs/account/01-requirements.md` 的 § 5，重点是 R-SAME-02、R-SAME-04、R-SAME-05。
4. 阅读现有代码：`Sources/QuietDesk/DeskModel.swift` 中的 `ensureHostListener`、`accept`、`acceptStandalone`、`requestConnectionApproval`、`closeHostListener`、共享启动对配对码的要求（搜索 `KeyStore.load` 与"待配置"相关文案）；`SharingView.swift`；`ConnectionApprovalPanel.swift`；`EmbeddedTailnet.swift` 的 `setSharing`。
5. 若 WP-12 已完成，先阅读它记录的 `DeskModel.swift` 改动点。
6. 在 `docs/account/09-work-packages.md` 确认 WP-11 已完成。未完成则停止并说明。

## 目标

macOS 被控端接受同账号设备的握手并签发 `full` 作用域的会话凭据；已登录时无需手动配对码即可共享；设备被移出账号后立即断开。

## 范围

- `AccountCredentialTable.swift`：内存会话凭据表。条目含凭据 ID、密钥、作用域、到期时间、对端设备 UUID。提供登记、查找、按设备清理、全部清理、到期清理。
- 监听：
  - 凭据查找先查会话凭据表，再查 `ApprovedConnectionStore`。
  - `onUnsecuredReady` 按首字节分流：`0x00` 走现有 8 位数字审批，`0x51` 走账号握手。
  - 账号握手用 `AccountExchange` 的被控侧。`decision.action` 为 `approve` 时直接放行；为 `confirm` 时弹出确认面板（07 § 8 文案，无 8 位数字），60 秒无操作视为拒绝。放行时先登记凭据再完成握手。
  - 握手连接沿用现有的入站准入限制，不占用控制会话名额。
- 每条已认证连接关联凭据 ID。以下时刻清理凭据并断开其名下的连接：快照 `revoked` 出现对应设备、退出登录、关闭「允许本账号设备直接连接」、凭据到期。
- 无手动配对码的共享（R-SAME-04）：已登录且未保存配对码时允许开启共享与自动共享。监听用仅存于内存、不显示、不保存的随机密钥占位。手动配对相关入口保持「待配置」，并显示 07 § 8 的说明。未登录时行为与基线一致。
- 「本机共享」页增加「允许本账号设备直接连接」与「每次连接仍需本机确认」，绑定内核设置。登录后首次进入时按 07 § 8 说明含义。
- 在共享状态、端口、UDP 可用性、本机地址变化时调用 `account.host.set`。共享端口变化时同时通知内置组网与账号内核。
- `full` 作用域连接的独立文件传输与端口映射服务放行；`desktop` 作用域的行为不变。端口映射的目标范围限制不变。
- 账号会话在现有的会话指示、「断开控制端」、流量统计里正常显示，名称用对端设备名。
- 会话结束后调用 `account.session.report`。

## 不在范围内

- 主控端改动（WP-12）。
- 设备 ID 与验证码界面、验证码模式握手、平台中继登记（WP-26）。

## 验收

- `swift build --product QuietDesk` 通过；`./scripts/run-all-checks.sh` 通过。
- `scripts/run-account-app-checks.sh` 新增检查，用真实内核与真实账号服务覆盖：同账号握手自动放行并可建立控制、视频、批量、文件、端口映射通道；开启现场确认后同意与拒绝与超时三种结果；关闭「允许本账号设备直接连接」后握手被拒且现有连接被断开；移除主控设备后 10 秒内其连接被断开、再次握手被拒（AC-04）；不同账号的握手被拒；凭据到期后被拒。
- 无配对码共享（AC-11）：已登录无配对码可开启共享且账号握手可用；用任意配对码走手动路由失败；未登录无配对码时共享仍为待配置。
- 回归：`./scripts/run-connection-approval-checks.sh`、`./scripts/run-credential-checks.sh`、`./scripts/run-port-mapping-checks.sh`、`./scripts/run-file-transfer-checks.sh`、`./scripts/run-multi-session-checks.sh` 通过。
- 预览构建走查「本机共享」的新开关、确认面板、无配对码说明并截图。

## 交付

1. 分支 `account/wp-13-macos-host`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；逐条回答 `docs/account/08-security.md` § 8。
