# WP-42 扩容与运维

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-42。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/05-server-design.md` 的 § 1、§ 5、§ 11，`docs/account/08-security.md` 的 § 6、§ 7，`docs/account/01-requirements.md` 的 R-LINE-02、§ 10。
3. 阅读 `server/README.md`、`server/deploy/` 与 WP-19、WP-22 的交付记录；阅读 `.github/workflows/release.yml` 与 `scripts/package-relay.py`，了解现有的打包与发布方式。
4. 在 `docs/account/09-work-packages.md` 确认 WP-19、WP-22 已完成。未完成则停止并说明。

## 目标

账号服务具备长期运营所需的运维能力：公共网络实例的扩容与账号迁移、备份与恢复、主密钥更换、指标、数据保留，以及发行打包。

## 范围

本工作包新增的命令与接口在规范里尚未定义。先按 `docs/account/README.md` 第 8 节的规范变更流程补全 `docs/account/05-server-design.md` 与 `server/README.md`，再实现。

- 实例扩容与迁移：
  - 后台可把实例设为"停止分配"。
  - 迁移单个账号或按实例批量迁移：在新实例创建用户，更新分配关系，推送 `lines.changed`；设备内核发现控制服务器地址变化后移除旧节点并在新实例入网；确认全部在线设备迁移后删除旧实例上的用户与节点。离线设备在下次上线时迁移，旧节点保留到那时或 30 天后清理。
  - 迁移进行中的账号在后台可见进度，可回滚到旧实例。
  - 容量告警：实例账号数或节点数达到上限的 80% 时在后台概览提示。
- 备份与恢复：`quietdesk-server backup --out <文件>` 在服务运行时生成一致的数据库快照；`restore` 在服务停止时恢复。备份不含主密钥，文档写明两者必须分开保管并一起恢复。
- 主密钥更换：`quietdesk-server keys rewrap --new-master-key-file <文件>` 在服务停止时用新主密钥重新加密全部加密列，过程可中断后重跑。
- 指标：`GET /metrics`，Prometheus 文本格式，只在回环地址或携带配置的令牌时可访问。至少包含：在线设备数、各接口请求数与错误数、长轮询连接数、进行中的会话数、有效临时互通授权数、策略写入次数与耗时、各实例与中继节点的健康状态。不引入新依赖。
- 数据保留：审计、连接记录、事件、已用或过期的令牌按设置定期清理，清理任务的最近运行时间与删除条数在后台可见。
- 账号删除：按 08 § 7 的保留规则级联清理，并有测试证明没有残留的加密凭据。
- 打包：`scripts/package-server.py` 生成 linux amd64 与 arm64 的归档（程序、部署文件、许可证、清单与校验值），写法与校验参照 `scripts/package-relay.py`，并配套单元测试。
- 发布工作流：在 `.github/workflows/release.yml` 里新增构建并上传账号服务归档的步骤。只新增，不改动现有步骤与触发条件。无法在本地验证远端运行时，在汇报里说明，由用户决定是否保留这一改动。

## 不在范围内

- 多副本高可用与外部数据库。
- 自动弹性伸缩。
- 推送与发布。

## 验收

- `./scripts/run-account-go-checks.sh` 通过，`go -C server test -race ./...` 通过。
- 迁移测试（两个假 Headscale 实例加假节点控制器的内核）：迁移后设备在新实例入网且旧节点被删除；迁移期间同账号连接可经其他线路继续；回滚恢复原状；离线设备上线后完成迁移；"停止分配"的实例不再接收新账号。
- `./scripts/run-account-headscale-checks.sh` 增加 `--migrate`：两个真实 Headscale 实例之间迁移一个账号的两台设备，迁移后连通与隔离检查通过。取不到 Headscale 时列为未验证项。
- 备份与恢复测试：运行中备份、停机恢复后数据一致；用错误的主密钥启动时明确失败。
- 主密钥更换测试：更换后全部加密列可用新密钥解密、旧密钥不可用；中途中断后重跑成功。
- 指标测试：未带令牌的非回环请求被拒；输出可被 Prometheus 文本格式解析器接受（用简单的行级校验）。
- `python3 -m unittest discover -s scripts/tests -p 'test_*.py'` 通过，含新增的打包测试。
- `python3 scripts/check-server-docker.py` 通过（需要 Docker，不可用时列为未验证项）。
- 工作流文件通过 YAML 语法检查，现有步骤的差异为零（给出 `git diff` 统计）。

## 交付

1. 分支 `account/wp-42-scale-ops`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；新增规范章节的清单；对发布工作流改动的说明与风险。
