# WP-01 线格式库 `account/wire`

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-01。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 完整阅读 `docs/account/03-wire-formats.md`，这是本任务的逐字节规范。
3. 阅读 `docs/account/04-server-api.md`，了解需要定义的数据结构与错误码。
4. 浏览 `relay/protocol.go`，了解仓库里 Go 代码的风格。
5. 本工作包没有前置依赖。

## 目标

新建 Go 模块 `account/`，实现包 `account/wire`。它是证书、请求签名、票据、握手报文和接口数据结构的唯一实现，账号服务、账号内核和测试都调用它。

## 范围

- `account/go.mod`：`module quietdesk/account`，`go 1.25.0`。`wire` 包只用标准库。
- 编码与标识（03 § 1、§ 2）：b64u、UUID 规范化、设备 ID 的解析与三位一组显示、各类 ID 的格式校验。
- 设备证书（03 § 3）：签发、解析、校验。校验接受公钥集合、期望的 `serverID`、当前时间。
- 请求签名（03 § 4）：构造待签名字节串、签名、校验。头名常量。
- 登录链接与设备码（03 § 5）：生成、解析、规范化。
- 工作量证明（03 § 6）：求解与校验。求解支持取消。
- 验证码（03 § 7）：三种形态的生成与规范化比较。固定密码的规范化。Argon2id 哈希留给内核，不在本包。
- `qd:` 地址（03 § 8）。
- `QDAX1`（03 § 9.2 至 9.5）：`V1`、`H1` 的编码与解析；`th1`、`th2`；密钥派生；`V2`、`H2` 的封装与打开；明文 JSON 的类型；失败原因常量及其中文提示。只提供纯函数，状态机属于 WP-08。
- 中继票据（03 § 12.1）：签发、解析、校验。
- 接口数据结构（04 全文）：阶段一接口的请求与响应类型、事件类型、错误码常量和统一的错误结构。阶段二、三的类型由后续工作包补充。
- 测试向量（03 § 13）：`account/wire/testdata/vectors.json` 由固定种子生成。提供 `go -C account test ./wire -run '^TestVectors$' -update` 重新生成，默认只校验。
- `scripts/run-account-go-checks.sh`：依次对 `account/` 和（存在时）`server/` 运行 `gofmt -l`、`go vet ./...`、`go test ./...`，任一失败即退出。写法参照 `scripts/run-all-checks.sh`。

## 不在范围内

- HTTP 客户端与服务端、数据库、内核状态机。
- 修改 `relay/`、`tailnet/` 和任何客户端代码。
- 把新脚本并入 `scripts/run-all-checks.sh` 与持续集成（WP-19 完成）。

## 验收

- `./scripts/run-account-go-checks.sh` 通过。
- `go -C account test -count=2 ./wire` 两次结果一致，`testdata/vectors.json` 无变化。
- `go -C account list -m all` 只列出本模块，没有第三方依赖。
- 测试至少覆盖：每种格式的往返；签名被篡改、前缀错误、超长、过期、`iss` 不符、`kid` 未知时校验失败；`QDAX1` 两端用各自密钥得到相同的 `kV`、`kH`，篡改 `V1` 或 `H1core` 任一字节后解密失败，篡改 `H1` 的签名后验签失败；`viewer` 票据的 `tgt` 与 `k` 判定。
- `git diff --check` 通过。

## 交付

1. 分支 `account/wp-01-wire`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：新增文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；给 WP-02、WP-07、WP-21 的注意事项。
