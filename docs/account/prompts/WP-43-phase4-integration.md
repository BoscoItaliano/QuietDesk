# WP-43 阶段四联调、压测与用户文档

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-43。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 完整阅读 `docs/account/01-requirements.md` 与 `docs/account/08-security.md`。
3. 阅读 `docs/account/09-work-packages.md` 的状态表与全部备注，以及 `BUILD-AND-CHECKS.md` 里 WP-38 至 WP-42 的记录。
4. 在状态表确认 WP-38 至 WP-42 已完成。未完成则停止并说明。

## 目标

确认账号体系在公开运营条件下可用：压力测试、全量安全复查、全部需求的最终核对、缺陷修复与文档收尾。

## 范围

- 压测工具 `server/cmd/quietdesk-loadtest`（或等效的 Go 基准程序）：用真实的账号内核逻辑模拟大量设备，接口客户端直连被测服务，节点控制器用假实现。场景：
  - 2000 台设备、400 个账号同时在线：登录、在线上报、长轮询、目录同步。
  - 每秒 5 次申请会话，持续 10 分钟，混合成功、目标不可达与验证失败。
  - 公共网络：假 Headscale 下 400 个账号的策略生成与写入；真实 Headscale 下 100 个账号的策略写入与一次临时互通授权的生效耗时。
  - 中继：50 条并发电路在限速与不限速下的转发。
  - 输出：各接口的延迟分位数、错误率、服务进程的内存与处理器占用、数据库大小增长。
- 把压测结果写入 `docs/account/` 下的新文档 `docs/account/10-capacity.md`：测试环境、数据、瓶颈、建议的单机容量上限与公共网络实例的账号数上限。数值必须来自实测，注明环境。
- 根据压测发现的问题做必要的修复（索引、锁、批量写入等），每个修复单独提交并附修复前后的数据。
- 全量安全复查：对照 08 § 2 的 T1 至 T18 与 § 4、§ 5、§ 6，逐条写明落实位置、测试名或缺口。复查全部日志输出点。列出仍然存在的风险。
- 最终需求核对：01 全文每条需求一行，标明状态（已交付、部分交付、未交付）与证据。
- 缺陷修复：超出范围或涉及产品决策的问题记录到状态表备注。
- 四端完整构建与既有校验；全部检查脚本。
- 用户与运维文档收尾：`docs/account.md`、`docs/security.md`、`server/README.md`（容量规划、监控、备份演练、滥用处置流程）、`relay/README.md`、`docs/development.md`、`README.md` 与 `README.en.md`。更新 `docs/account/README.md` 的文档状态为"已实施"，并在 `docs/account/09-work-packages.md` 末尾增加"后续事项"一节，汇总各工作包备注里的遗留。

## 不在范围内

- 新功能。
- 在公网环境或真实用户数据上做压测。

## 验收

- 压测可重复运行：给出命令、参数与耗时，结果文件放 `outputs/`，摘要写入 `docs/account/10-capacity.md`。
- 以下全部通过：`./scripts/run-all-checks.sh`、`./scripts/run-account-go-checks.sh`、`./scripts/run-account-headscale-checks.sh` 的全部模式、`./scripts/run-account-exchange-checks.sh`、`./scripts/run-account-app-checks.sh`、`./scripts/run-account-interop-checks.sh`、`./scripts/run-mobile-interop-checks.sh`、`./scripts/run-windows-interop-checks.sh`、`./scripts/run-relay-server-checks.sh`、`./scripts/run-relay-client-checks.sh` 的全部模式、`python3 -m unittest discover -s scripts/tests -p 'test_*.py'`。
- `python3 scripts/check-relay-docker.py` 与 `python3 scripts/check-server-docker.py` 通过（需要 Docker，不可用时列为未验证项）。
- 四端构建产物的既有校验全部通过，版本号一致。
- 文档里的本地链接与锚点全部有效。
- 记录里有最终需求核对表、安全复查表与真机待验清单。

## 交付

1. 分支 `account/wp-43-phase4-integration`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；容量结论；最终需求核对表；安全复查表；仍需用户在真机或真实账号上确认的清单。
