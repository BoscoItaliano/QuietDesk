# WP-32 服务端：个人线路与凭据托管

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-32。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/05-server-design.md` 的 § 3、§ 6、§ 9，`docs/account/04-server-api.md` 的 § 5、§ 6，`docs/account/01-requirements.md` 的 R-LINE-05 至 R-LINE-08。
3. 完整阅读 `docs/account/08-security.md` 的 § 3 第 4 条、§ 5（出站请求）与 T14、T16。
4. 阅读 `docs/account/README.md` § 9 列出的 Tailscale 预授权密钥与 OAuth 客户端资料。实现前核对 `POST /api/v2/oauth/token` 与 `POST /api/v2/tailnet/-/keys` 的当前请求格式，与 05 § 6 不一致时按规范变更流程修正文档。
5. 阅读 WP-05、WP-06 的交付记录。
6. 在 `docs/account/09-work-packages.md` 确认 WP-06 已完成。未完成则停止并说明。

## 目标

账号可以在个人中心配置自己的 Headscale 与官方 Tailscale 线路，三种接入方式都可用。配置后线路出现在该账号全部设备的线路列表里。

## 范围

- 迁移：`account_lines`（05 § 3）。凭据列用主密钥加密。
- 出站校验（08 § 5）：独立的包，供本工作包与以后的出站请求使用。实现五条规则，含"拨号时固定使用通过校验的地址"。管理员允许名单存于设置。
- `internal/lines` 的个人线路：
  - 增删改与启停。每账号每种 `kind` 最多一条（R-LINE-06）。控制服务器地址的规范化与校验沿用内置节点的规则（只允许 HTTPS，不含账号、查询串、片段）。
  - 六种 `kind` 与 `enrollment` 组合按 05 § 6 的表处理 `enroll`。
  - `managed` 方式保存前先试签一把密钥并立即作废，失败则不保存并返回具体原因。
  - `shared_key` 方式记录用户填写的到期时间。
  - 访问用户的 Headscale 复用 WP-05 的接口客户端，但必须经出站校验。访问官方 Tailscale 只允许 `api.tailscale.com`。
- 接口：`GET /lines` 返回个人线路（`priority` 默认 10）；`POST /lines/{id}/enroll` 与 `POST /lines/{id}/node` 支持个人线路。个人线路的节点地址取设备上报值，`verified` 为假。
- 线路变化时向账号下全部设备推送 `lines.changed`。
- 账号权限 `personalLines` 为假时不能新增，已有线路的 `available` 为假、`reason` 为 `disabled`。
- 服务信息的 `features.personalLines` 由设置决定。`/admin/settings` 增加该开关与出站允许名单。
- `/me/lines`：线路列表、新增与编辑表单、启停与删除。选择 `managed` 时在保存前显示 08 § 3 第 4 条的说明并要求确认。凭据只写不读：已保存的凭据不回显，只显示是否已配置与到期时间。到期前 7 天显示提醒。
- 审计：线路的增删改与每次签发密钥（不记录密钥内容）。

## 不在范围内

- 内核与客户端（WP-33 起）。
- 自托管中继节点的同步（WP-36）。
- 公共网络的任何行为变更。

## 验收

- `./scripts/run-account-go-checks.sh` 通过。
- 出站校验测试：`http` 被拒；解析到回环、私有、链路本地、`100.64.0.0/10`、唯一本地地址的主机被拒；校验通过后解析结果变为内网地址时拨号失败；重定向不被跟随；超时与响应体上限生效；允许名单放行内网地址。
- 线路测试（假 Headscale 与假 Tailscale 接口）：六种组合的 `enroll` 结果；`managed` 试签失败不保存；每种 `kind` 第二条被拒；权限关闭后的 `available`；线路增删触发 `lines.changed`；另一个账号看不到也操作不了本账号的线路；凭据在数据库里是密文，页面与接口响应里不回显。
- 处理器测试：`/me/lines` 的 CSRF 与越权；`managed` 未确认说明时不保存。
- 日志里检索不到 API Key、OAuth 密钥、预授权密钥。

## 交付

1. 分支 `account/wp-32-server-personal-lines`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；逐条回答 `docs/account/08-security.md` § 8；Tailscale 接口与文档的差异。
