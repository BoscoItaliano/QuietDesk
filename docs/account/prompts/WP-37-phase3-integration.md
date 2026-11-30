# WP-37 阶段三联调与用户文档

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-37。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 完整阅读 `docs/account/01-requirements.md` 的 § 4 与 `docs/account/08-security.md`。
3. 阅读 `docs/account/09-work-packages.md` 的状态表与全部备注，以及 `BUILD-AND-CHECKS.md` 里 WP-32 至 WP-36 的记录。
4. 在状态表确认 WP-34、WP-35、WP-36 已完成。未完成则停止并说明。

## 目标

确认阶段三作为一个整体可用：个人线路三种接入方式的端到端检查、缺陷修复与用户文档。

## 范围

- 扩展 `scripts/run-account-headscale-checks.sh`，增加 `--personal`：启动第二个真实 Headscale 作为"用户自建"实例，分别以 `managed`、`shared_key`、`interactive` 三种方式配置为个人线路，验证两台同账号设备入网、线路计划里个人线路在公共网络之前、经个人线路完成握手与回显往返。`interactive` 用 Headscale 命令行批准节点。出站校验对回环地址的限制通过测试专用的允许名单放行，并在记录里说明。
- 官方 Tailscale 的 `managed` 与 `shared_key` 只能用假接口覆盖。在记录里明确写为"未对真实服务验证"，并列出需要用户用真实账号确认的步骤。
- 扩展 `scripts/run-account-interop-checks.sh`：公共网络不可用时同账号连接改走个人线路；停用个人线路后回到公共网络；账号同步的中继节点可用于手动中继连接。
- 逐条核对 R-LINE-05 至 R-LINE-09，列出证据。
- 缺陷修复：每个修复单独提交。超出范围或涉及产品决策的问题记录到状态表备注。
- 安全复查：对照 08 的 T14、T16 与 § 5，复查出站校验的每条规则、凭据的加密与不回显、日志。
- 四端完整构建与既有校验。
- 用户文档：更新 `docs/account.md`（个人线路的三种接入方式及各自的取舍、到期与更新、与手动节点的关系、自托管中继同步）、`docs/tailscale.md`、`docs/relay.md`、`docs/security.md`、`docs/usage.md`、`docs/mobile.md`、`docs/windows.md`、`server/README.md`（出站允许名单）、`README.md` 与 `README.en.md`。

## 不在范围内

- 阶段四的功能。

## 验收

- 以下全部通过：`./scripts/run-all-checks.sh`、`./scripts/run-account-go-checks.sh`、`./scripts/run-account-headscale-checks.sh --connectivity --grants --personal`、`./scripts/run-account-exchange-checks.sh`、`./scripts/run-account-app-checks.sh`、`./scripts/run-account-interop-checks.sh`、`./scripts/run-mobile-interop-checks.sh`、`./scripts/run-windows-interop-checks.sh`。
- 四端构建产物的既有校验全部通过。
- 文档里的本地链接与锚点全部有效。
- 记录里有需求对照表与"需用真实官方 Tailscale 账号确认"的步骤清单。

## 交付

1. 分支 `account/wp-37-phase3-integration`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；需求对照表；安全复查结论；需用户用真实账号确认的清单。
