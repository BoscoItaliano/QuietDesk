# WP-02 服务端骨架、数据层与密钥

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-02。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/05-server-design.md` 的 § 1 至 § 3、§ 12，`docs/account/04-server-api.md` 的 § 1、§ 2、§ 9，`docs/account/02-architecture.md` 的 § 11。
3. 阅读 `docs/account/08-security.md` 的 § 6。
4. 在 `docs/account/09-work-packages.md` 确认 WP-01 已完成。

## 目标

新建 Go 模块 `server/`，交付可启动的账号服务骨架：配置、数据库与迁移、主密钥加密、签名密钥、HTTP 基础设施、服务信息接口。后续工作包在此之上添加业务。

## 范围

- `server/go.mod`：`module quietdesk/server`，`go 1.25.0`，用 `replace quietdesk/account => ../account` 引用 WP-01。依赖只用 05 与 02 § 11 允许的清单，新依赖须发布满 7 天并固定版本。
- `cmd/quietdesk-server`：子命令 `serve`、`init`、`version`、`keys list`、`keys rotate`，参数见 05 § 1。主密钥文件缺失、格式不对或权限不是 0600 时拒绝启动。
- 监听：提供 TLS（`--tls-cert`、`--tls-key`），或 `--behind-proxy`。后者只允许绑定回环或私有地址，并从可信转发头取来源 IP。
- `internal/store`：SQLite（WAL、外键），内嵌迁移。本工作包建立 05 § 3 中未标注阶段二、三的全部表。迁移前把数据库复制为带时间戳的备份。
- `internal/secret`：主密钥 AES-256-GCM，加密值带版本字节。
- `internal/keys`：证书与票据签名密钥的生成、加密保存、加载、轮换与退役。
- `internal/config`：运行期设置的读写与默认值（注册方式 `closed`、证书有效期 604800 秒、在线上报间隔 30 秒、04 § 10 的限流默认值）。
- `internal/httpx`：路由、统一错误结构、请求体上限、来源 IP、访问日志（不记录请求体与敏感头）、崩溃恢复。
- `internal/ratelimit`：按键的令牌桶与失败计数，时间可注入。
- `internal/audit`：写入接口。
- 接口：`GET /api/v1/server/info`（04 § 2）；`GET /healthz` 返回数据库与密钥是否就绪。
- 时钟接口，供所有包注入。

## 不在范围内

- 账号、设备、认证、事件、线路的业务逻辑与接口。
- 网页、邮件、部署文件。

## 验收

- `./scripts/run-account-go-checks.sh` 通过，且覆盖 `server/`。
- 在 `work/` 下的临时目录里：`init` 成功并生成 `serverID` 与两把签名密钥；用 `--behind-proxy --listen 127.0.0.1:<端口>` 启动后，`curl` 取得的服务信息字段齐全且与 04 § 2 一致；`keys rotate --kind cert` 后服务信息同时返回新旧两把公钥。
- 测试覆盖：迁移从空库到最新版本；加密值被篡改时解密失败；主密钥文件权限过宽时拒绝启动；`--behind-proxy` 绑定公网地址时拒绝启动；限流在注入时钟下的行为。
- `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go -C server build ./...` 与 `GOARCH=arm64` 均成功。

## 交付

1. 分支 `account/wp-02-server-skeleton`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。新增依赖及其版本、许可证写进记录。
3. 最终汇报包含：包结构；每条验收的命令与结果；未验证项及原因；规范变更（如有）；逐条回答 `docs/account/08-security.md` § 8。
