# WP-21 平台中继票据鉴权

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-21。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 完整阅读 `docs/account/03-wire-formats.md` 的 § 12、§ 13，以及 `docs/relay-protocol.md`。
3. 阅读现有代码：`relay/server.go`、`relay/protocol.go`、`relay/cmd/quietdesk-relay/main.go`、`relay/server_test.go`、`relay/README.md`、`relay/Dockerfile`、`scripts/run-relay-server-checks.sh`、`scripts/package-relay.py`。
4. 在 `docs/account/09-work-packages.md` 确认 WP-01 已完成。未完成则停止并说明。

## 目标

QuietDesk 中继节点在现有接入码鉴权之外，支持账号服务签发的票据。只配置接入码的节点行为逐字节不变。

## 范围

- `relay/` 保持零依赖。票据的解析与校验按 03 § 12.1 在本模块内实现，不引用 `account/`。
- `Message` 增加可选字符串字段 `ticket`（JSON 名 `ticket`，省略时不出现）。
- `Config` 增加票据公钥集合、接受的签发方、节点 ID。接入码变为可选，但接入码与票据公钥至少配置一种，否则拒绝启动。
- 鉴权（03 § 12.2）：带票据且节点配置了票据公钥时按票据鉴权，否则按接入码。逐操作校验 `register`、`accept`、`connect`、`datagram`、`info`。失败统一返回现有的 `unauthorized`。
- 票据方式的 `register` 不读写归属登记，也不触发状态文件写入。接入码方式的归属逻辑不变。
- 到期时间只在处理操作时检查，已建立的登记、电路和租约不受影响。
- 能力列表在配置了票据公钥时增加 `ticket`。
- 命令行参数按 03 § 12.3。公钥文件每行 `kid` 空格 b64u 公钥，忽略空行与 `#` 开头的行，格式错误拒绝启动。
- 健康接口增加票据通过与拒绝的计数。
- 测试向量：把 `account/wire/testdata/vectors.json` 的票据部分复制为 `relay/testdata/ticket-vectors.json`。在 `scripts/run-account-go-checks.sh` 里加一步比对两份票据向量一致。
- 文档：`docs/relay-protocol.md` 增加票据一节；`relay/README.md` 增加票据方式的启动参数与说明。

## 不在范围内

- 限速字段 `kbps` 的执行与用量上报（WP-39）。票据里的该字段解析后忽略。
- 客户端代码（WP-24、WP-25）与账号服务（WP-22）。
- 部署脚本 `quietdesk-relay.sh`、`deploy.sh` 的票据支持。

## 验收

- `go -C relay vet ./...` 与 `go -C relay test -race ./...` 通过。`go -C relay list -m all` 只列出本模块。
- 现有测试一个不改且全部通过。`./scripts/run-relay-server-checks.sh`、`./scripts/run-relay-connection-checks.sh`、`./scripts/run-relay-client-checks.sh` 通过。
- 新测试覆盖：向量里的有效与无效票据；`host` 票据登记并接受电路；`viewer` 票据只能连接其 `tgt`，换目标被拒；用 `viewer` 票据登记被拒；过期、`iss` 不符、`node` 不符、`kid` 未知、签名被篡改均为 `unauthorized`；票据到期后已建立的电路继续转发；同一节点同时接受接入码客户端与票据客户端；只配置票据公钥时接入码请求被拒；票据登记不写状态文件。
- `python3 scripts/check-relay-docker.py` 通过（需要 Docker，不可用时列为未验证项）。
- `python3 -m unittest scripts/tests/test_relay_package.py scripts/tests/test_relay_deploy.py scripts/tests/test_relay_manager.py scripts/tests/test_relay_provision.py` 通过。

## 交付

1. 分支 `account/wp-21-relay-ticket`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；逐条回答 `docs/account/08-security.md` § 8。
