# WP-30 管理后台：中继、会话记录与 ID 连接策略

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-30。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/05-server-design.md` 的 § 7、§ 8、§ 9，`docs/account/01-requirements.md` 的 § 7、R-OPS-04、R-OPS-07。
3. 阅读 WP-06 与 WP-22 的交付记录。
4. 在 `docs/account/09-work-packages.md` 确认 WP-22 已完成。未完成则停止并说明。

## 目标

管理后台与个人中心提供阶段二的页面：平台中继节点、连接记录、ID 连接策略。

## 范围

- `/admin/relays`：节点列表、新增、编辑、启停、删除；健康状态、版本与能力；显示节点应使用的启动参数与票据公钥文件内容（可复制）；票据签名密钥轮换后的提示。节点不具备 `ticket` 能力时如实标出。
- `/admin/sessions`：进行中的会话与历史记录，按账号、设备 ID、时间、结果筛选；可结束进行中的会话（等同服务端 `end`，并撤销临时互通授权）。
- `/admin/settings` 增加：是否开启 ID 连接；04 § 10 的三项会话配额；失败自动暂停的阈值与时长。
- `/admin/accounts/{id}` 增加：`idConnectOut` 与 `idConnectIn` 开关；当前是否处于自动暂停及解除按钮。
- `/admin/networks` 增加：每个实例的临时互通授权开关、上限、当前有效授权数。
- `/admin` 概览增加：平台中继健康、今日 ID 连接次数与失败次数。
- `/me/sessions`：本账号设备的连接记录（作为主控与作为被控）。
- 全部新增的管理操作写审计。角色规则不变：`admin` 不能修改中继与系统设置。

## 不在范围内

- 滥用面板、封禁、举报（WP-38）。
- 设备接口与内核。

## 验收

- `./scripts/run-account-go-checks.sh` 通过。
- 处理器测试覆盖：各页面的角色访问控制与 CSRF；新增中继节点后服务信息的 `features.platformRelay` 变化；关闭 ID 连接后 `POST /sessions` 返回 `not_allowed`；管理员结束会话后双方收到 `session.ended` 且授权被撤销；解除自动暂停后可再次发起；`/me/sessions` 只显示本账号的记录。
- 在临时目录启动服务，用 `curl` 带 Cookie 走通：新增中继节点、修改配额、查看会话。命令与结果写进记录。

## 交付

1. 分支 `account/wp-30-console-phase2`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；页面清单与未做浏览器走查的说明。
