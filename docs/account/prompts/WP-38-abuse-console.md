# WP-38 服务端：封禁、黑名单、举报与滥用面板

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-38。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/08-security.md` 的 § 2、§ 4，`docs/account/01-requirements.md` 的 § 8，`docs/account/05-server-design.md` 的 § 3、§ 4、§ 9，`docs/account/04-server-api.md` 的 § 9、§ 10。
3. 阅读 WP-22、WP-30 的交付记录（失败计数、自动暂停与审计标记的现状）。
4. 在 `docs/account/09-work-packages.md` 确认 WP-30 已完成。未完成则停止并说明。

## 目标

账号服务具备公开运营所需的处置手段：封禁账号与设备、IP 与邮箱域名黑名单、用户举报、滥用面板，以及可调的工作量证明难度。对应 R-OPS-05。

## 范围

本工作包新增的接口与表在规范里尚未定义。先按 `docs/account/README.md` 第 8 节的规范变更流程补全 `docs/account/04-server-api.md`、`docs/account/05-server-design.md`、`docs/account/06-kernel.md`、`docs/account/08-security.md` 的相应章节，再实现。

- 封禁设备：管理员封禁后该设备被撤销，其 `deviceUUID` 与设备公钥进入封禁表，再次登记返回 `account_disabled`。可解除。
- 封禁账号：沿用现有的账号禁用，增加封禁原因与到期时间（可永久）。
- IP 黑名单：按地址或网段，可设到期时间。命中时公开接口、引导接口与网页登录返回统一的 `rate_limited`，不暴露被封禁的事实。
- 邮箱域名黑名单：注册时拒绝，提示更换邮箱。
- 举报：设备接口 `POST /api/v1/reports`，请求含被举报的设备 ID 或会话 ID、原因分类与可选说明（上限 500 字）。每账号每日 10 次。账号内核增加操作 `report.submit`。原生界面的举报入口由 WP-41 完成。
- `/admin/abuse`：封禁列表与操作；IP 与邮箱域名黑名单；举报队列（处理、忽略、对被举报方封禁）；被多个账号触发验证失败的目标；被自动暂停的账号。
- `/admin/settings` 增加：各用途的工作量证明难度；注册限流；举报上限。
- 全部处置操作写审计，并可按账号、设备、IP 检索。
- 被封禁账号的在线设备立即收到 `account.signedOut`，其公共网络节点被删除。

## 不在范围内

- 原生界面（WP-41）。
- 自动化的风控模型。只做规则与人工处置。
- 中继限速（WP-39）。

## 验收

- `./scripts/run-account-go-checks.sh` 通过。
- 测试覆盖：被封禁设备无法用原标识与原公钥重新登记；封禁到期后恢复；IP 黑名单命中时的响应与普通限流不可区分；网段匹配含 IPv6；邮箱域名黑名单；举报的配额、越权（只能举报与自己有过会话或来访事件的对象）与队列处置；`admin` 角色可处置举报但不能改系统设置；封禁账号后其设备在 2 秒内收到登出事件且节点被删除。
- 在临时目录启动服务，用 `curl` 走通：封禁设备、加入 IP 黑名单、提交并处理一条举报。命令与结果写进记录。
- 日志与审计里不出现举报人以外的多余个人信息。

## 交付

1. 分支 `account/wp-38-abuse-console`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；新增规范章节的清单；逐条回答 `docs/account/08-security.md` § 8。
