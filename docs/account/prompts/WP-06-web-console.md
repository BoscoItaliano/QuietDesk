# WP-06 管理后台与个人中心

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-06。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/05-server-design.md` 的 § 9、§ 10，`docs/account/01-requirements.md` 的 § 2、§ 7、§ 8。
3. 阅读 `docs/account/08-security.md` 的 T1、T15 与 § 4。
4. 在 `docs/account/09-work-packages.md` 确认 WP-04、WP-05 已完成。未完成则停止并说明。

## 目标

账号服务提供中文网页：首次启动向导、登录注册与找回密码、个人中心、管理后台。阶段一的页面见 05 § 9 的表格。

## 范围

- `internal/web` 与 `web/`：`html/template` 模板、少量原生 JavaScript、手写样式表，用 `embed` 打进程序。不使用前端构建工具和外部资源。
- 会话：随机会话 ID，库里存哈希；Cookie 属性、空闲与绝对超时、CSRF 令牌、安全响应头按 05 § 9。
- `/setup`：仅在没有超级管理员时可访问。创建超级管理员，设置对外地址，接入第一个 Headscale 实例并显示自检结果。可跳过实例接入。
- 认证页：`/login`（含两步验证）、`/register`（按注册方式显示，`invite` 需邀请码）、`/verify`、`/forgot`、`/reset`。浏览器端用 Web Crypto 完成工作量证明。
- `/link/{token}`：消费 WP-03 签发的一次性令牌并建立网页会话。
- 个人中心：`/me`、`/me/devices`（改名、移除）、`/me/enroll`（登录链接二维码，`rsc.io/qr` 生成；设备码查询与确认）、`/me/security`（改密、两步验证开启与关闭、恢复码）。
- 管理后台：`/admin`、`/admin/accounts` 及详情、`/admin/devices`、`/admin/networks`、`/admin/invites`、`/admin/settings`、`/admin/audit`。功能见 R-ADM-01 至 R-ADM-07 中属于阶段一的部分。
- 角色与权限按 05 § 9 末尾的规则。全部管理操作写审计。
- 邮件服务未配置时，`open` 与 `invite` 不可选并说明原因。状态如实显示：实例不健康、容量已满、邮件未配置。
- 界面风格简洁一致，可在 1280 宽的桌面浏览器和手机浏览器上使用。

## 不在范围内

- 阶段二及以后的页面（中继、会话记录、个人线路、滥用面板）。
- 浏览器自动化测试。
- 设备接口的行为变更。

## 验收

- `./scripts/run-account-go-checks.sh` 通过。
- 处理器测试覆盖：未登录访问受保护页面被重定向；缺少或错误的 CSRF 令牌被拒；`user` 访问 `/admin` 被拒；`admin` 不能管理管理员账号、公共网络和系统设置；`/setup` 在已有超级管理员后不可访问；三种注册方式的行为；邮箱未验证不能登录；找回密码不泄露邮箱是否存在；改密后设备被撤销；两步验证的开启、登录与恢复码；一次性链接只能用一次且 60 秒后失效。
- 在 `work/` 的临时目录启动服务（邮件写日志、假 Headscale 或真实实例均可），用 `curl` 带 Cookie 走通：向导、创建账号、登录、生成登录链接、接入实例、修改注册方式。把命令与结果写进记录。
- 所有页面的响应头包含 05 § 9 列出的安全头。

## 交付

1. 分支 `account/wp-06-web-console`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；逐条回答 `docs/account/08-security.md` § 8；页面清单与未做浏览器走查的说明。
