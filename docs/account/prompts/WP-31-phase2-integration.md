# WP-31 阶段二联调与用户文档

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-31。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 完整阅读 `docs/account/01-requirements.md` 的 § 6、§ 8、§ 11，`docs/account/08-security.md`。
3. 阅读 `docs/account/09-work-packages.md` 的状态表与全部备注，以及 `BUILD-AND-CHECKS.md` 里 WP-21 至 WP-30 的记录。
4. 在状态表确认 WP-26 至 WP-30 已完成。未完成则停止并说明。

## 目标

确认阶段二作为一个整体可用：跨组件互通检查、验收场景核对、缺陷修复、平台中继的部署支持与用户文档。

## 范围

- 扩展 `scripts/run-account-interop-checks.sh`：真实账号服务、真实 Headscale、WP-21 的真实中继、多个真实内核，覆盖：
  - AC-08：同实例经临时互通授权连接，结束后再次不可达。
  - AC-09：不同实例或未加入公共网络时经平台中继连接；支持的组合验证打洞直连。
  - AC-10：5 次错误后的换码与锁定。
  - Swift 与 Rust 两套核心在主控与被控上的四种组合。
  - 账号服务不可达时 ID 连接明确失败，同账号连接不受影响。
  - 失败累计后主控账号被自动暂停。
- 逐条核对 R-ID-01 至 R-ID-11 与 R-OPS-04，列出证据。
- 平台中继的部署支持：`relay/` 的部署脚本与 Compose 支持票据参数（票据公钥文件、签发方、节点 ID），接入码变为可选；`server/deploy/compose.yaml` 增加可选的中继服务；`server/README.md` 与 `relay/README.md` 说明平台中继的部署、公钥更新与轮换。对应的 Python 测试同步更新。
- 缺陷修复：联调发现的问题在本工作包修复，每个修复单独提交。超出范围或涉及产品决策的问题记录到状态表备注。
- 安全复查：对照 08 § 2 的 T7 至 T13 逐条写明落实位置或缺口；复查验证码模式握手的校验顺序与失败路径、票据校验、会话牵线的信息泄露面。
- 四端完整构建与既有校验。
- 用户文档：更新 `docs/account.md`（设备 ID 与验证码、连接权限、固定密码、信任与撤销、锁定说明、常见问题）、`docs/usage.md`、`docs/mobile.md`、`docs/windows.md`、`docs/security.md`、`docs/relay.md`（平台中继与票据）、`docs/relay-protocol.md`、`README.md` 与 `README.en.md`。截图用合成数据并标注。

## 不在范围内

- 阶段三及以后的功能。

## 验收

- 以下全部通过：`./scripts/run-all-checks.sh`、`./scripts/run-account-go-checks.sh`、`./scripts/run-account-headscale-checks.sh --connectivity --grants`、`./scripts/run-account-exchange-checks.sh`、`./scripts/run-account-app-checks.sh`、`./scripts/run-account-interop-checks.sh`、`./scripts/run-mobile-interop-checks.sh`、`./scripts/run-windows-interop-checks.sh`、`./scripts/run-relay-server-checks.sh`、`./scripts/run-relay-client-checks.sh` 的全部模式、`python3 -m unittest discover -s scripts/tests -p 'test_*.py'`。
- `python3 scripts/check-relay-docker.py` 与 `python3 scripts/check-server-docker.py` 通过（需要 Docker，不可用时列为未验证项）。
- 四端构建产物的既有校验全部通过。
- 文档里的本地链接与锚点全部有效。
- 记录里有验收场景对照表与临时互通授权、中继线路的实测建连耗时。

## 交付

1. 分支 `account/wp-31-phase2-integration`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；验收场景对照表；安全复查结论；真机待验清单；建议在阶段三之前处理的遗留问题。
