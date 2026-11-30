# WP-19 账号服务部署包与持续集成

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-19。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/05-server-design.md` 的 § 1、§ 11、§ 12，`docs/account/08-security.md` 的 § 6。
3. 阅读现有做法：`relay/Dockerfile`、`relay/compose.yaml`、`relay/deploy.sh`、`relay/README.md`、`scripts/build-relay.sh`、`scripts/check-relay-docker.py`、`scripts/package-relay.py`、`.github/workflows/ci.yml`、`.github/workflows/relay-docker.yml`、`scripts/run-all-checks.sh`。
4. 在 `docs/account/09-work-packages.md` 确认 WP-06 已完成。未完成则停止并说明。

## 目标

账号服务可以用一条命令部署：容器镜像、含 Headscale 的 Compose、初始化脚本和部署文档。账号相关的 Go 检查进入总检查脚本与持续集成。

## 范围

- `server/deploy/Dockerfile`：多阶段构建，`CGO_ENABLED=0`，非 root 运行，只读根文件系统可用，带健康检查。构建上下文需要包含 `account/` 与 `server/`。
- `server/deploy/compose.yaml`：`quietdesk-server` 与 `headscale`（镜像版本固定为 v0.29.8 的摘要或标签）。Headscale 的管理接口只在 Compose 内部网络可达。数据卷分开。
- `server/deploy/headscale/config.yaml`：`policy.mode: database`，启用内置 DERP，其余取安全的默认值，带注释说明必须修改的项。
- `server/deploy/deploy.sh`：生成主密钥文件（0600）、初始化数据目录、启动 Headscale 并创建 API Key、把实例写入账号服务、等待健康检查、输出首次访问地址。重复运行不破坏已有数据。
- `server/README.md`：部署、升级、备份与恢复、证书与反向代理示例、主密钥保管、签名密钥轮换、常见故障。中文，风格与 `relay/README.md` 一致。
- `scripts/build-server.sh`：产出 linux amd64 与 arm64 程序到 `outputs/server/`，版本取 `version.json`。
- `scripts/check-server-docker.py`：在隔离的 Compose 项目里起环境，检查健康、向导可访问、创建管理员、接入实例自检通过，结束后清理。
- `scripts/run-all-checks.sh`：加入 `./scripts/run-account-go-checks.sh`。若 `scripts/run-account-exchange-checks.sh` 已存在也加入。
- `.github/workflows/`：新增可被 `ci.yml` 调用的工作流，运行 `run-account-go-checks.sh`、`run-account-headscale-checks.sh` 与 `check-server-docker.py`。动作版本按现有文件的方式固定到提交号。不改 `release.yml`。
- 第三方声明：`server/THIRD-PARTY.md` 列出服务端依赖及许可证。

## 不在范围内

- 发布流程与镜像推送。
- 平台中继的部署（阶段二）。
- 任何业务代码改动。

## 验收

- `./scripts/build-server.sh` 成功，两个产物可执行且 `version` 输出正确。
- `docker build -f server/deploy/Dockerfile .` 成功；`python3 scripts/check-server-docker.py` 通过。Docker 不可用时列为未验证项。
- `./scripts/run-all-checks.sh` 通过。
- 工作流文件通过 `python3 -c "import yaml,sys; yaml.safe_load(open(sys.argv[1]))"` 的语法检查；说明未在远端实际运行。
- `deploy.sh` 在临时目录连续运行两次，第二次不改变主密钥与数据库里的 `serverID`。
- 仓库内没有新增被 `.gitignore` 忽略却需要提交的文件；没有提交任何密钥或证书。

## 交付

1. 分支 `account/wp-19-deploy-ci`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；部署步骤的最短路径说明。
