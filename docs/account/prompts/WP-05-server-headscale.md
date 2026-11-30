# WP-05 服务端公共网络池与 Headscale 集成

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-05。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/05-server-design.md` 的 § 5、§ 12，`docs/account/04-server-api.md` 的 § 6。
3. 阅读 `docs/account/01-requirements.md` 的 § 4、`docs/account/08-security.md` 的 T11、T12。
4. 阅读 `docs/account/README.md` § 9 列出的 Headscale 资料。实现前用目标版本的 `/swagger/v1/openapiv2.json`（v0.29.8） 核对每个接口的路径与字段，与 05 § 5.2 不一致时按规范变更流程修正文档。
5. 在 `docs/account/09-work-packages.md` 确认 WP-03 已完成。未完成则停止并说明。

## 目标

账号服务能管理一组公共 Headscale 实例：分配账号、创建用户、签发一次性预授权密钥、核实节点、整体生成并写入隔离策略、清理节点、检查健康。

## 范围

- `internal/headscale`：05 § 5.2 列出的接口。Bearer API Key，超时 10 秒，不跟随重定向。
- `internal/lines`：
  - 实例的增删改查与接入自检（版本不低于 v0.29.8、API Key 可用、策略可写）。供 WP-06 的页面调用。
  - 账号分配规则与容量判断（05 § 5.1）。
  - 接口 `GET /lines`、`POST /lines/{id}/enroll`、`POST /lines/{id}/node`（04 § 6）。本阶段列表只含公共网络。
  - 策略生成与写入（05 § 5.3）：`explicit` 与 `autogroup_self` 两种隔离方式，确定性排序，内容不变不写，500 毫秒合并，失败退避，"等待某版本生效"的接口。生成器要预留临时互通授权的输入（WP-22 使用）。
  - 节点核实（05 § 5.4）：以 Headscale 返回的地址为准。
  - 清理：设备撤销时删节点，账号删除时删节点与用户并重写策略，每 10 分钟对账孤儿节点。
  - 健康检查（05 § 5.5）与线路的 `available`、`reason`。
- 账号权限 `platformNetwork` 为假时线路 `reason` 为 `disabled`。
- 入网密钥限流按 04 § 10。
- 假 Headscale：实现所用接口的 `httptest` 服务，供单元测试与后续工作包使用。
- `scripts/run-account-headscale-checks.sh`：取得固定版本 v0.29.8 的 Headscale 程序（优先用环境变量 `QUIETDESK_HEADSCALE_BIN`；否则按本机系统与架构下载到 `work/account-headscale/`，用发行页的校验文件核对 SHA-256），以 `policy.mode: database` 在回环地址启动，用其命令行创建 API Key，然后运行带构建标签 `headscale` 的集成测试。

## 不在范围内

- 个人线路、临时互通授权的业务流程、中继、网页。
- 用真实节点验证连通与隔离（WP-09 在同一脚本上扩展）。

## 验收

- `./scripts/run-account-go-checks.sh` 通过。
- 单元测试覆盖：分配选择账号数最少的实例；容量已满与实例不健康时的 `available` 与 `reason`；同一账号两次入网不重复建用户；策略生成的确定性与"无变化不写入"；写入失败后的重试；节点地址以 Headscale 为准，设备谎报地址时 `verified` 为假；设备撤销后节点被删除。
- `./scripts/run-account-headscale-checks.sh` 对真实 Headscale 通过：自检、建用户、签密钥、两种隔离方式的策略被接受、带一条临时互通授权形态规则的策略被接受、写入后读回一致。无法下载时在汇报里说明并列为未验证项。
- 在记录里写明实测的策略写入耗时（10 个账号与 200 个账号两档）。

## 交付

1. 分支 `account/wp-05-server-headscale`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；Headscale 接口与文档的差异清单；给 WP-09、WP-22 的注意事项。
