# WP-07 账号内核基础：存储、登录、目录与事件

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-07。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 完整阅读 `docs/account/06-kernel.md`。本工作包实现其中 § 1 至 § 6、§ 11、§ 12 里不涉及线路、选路和握手的部分。
3. 阅读 `docs/account/04-server-api.md` 的 § 1 至 § 5、§ 8、§ 9，`docs/account/03-wire-formats.md` 的 § 3 至 § 6。
4. 阅读 `docs/account/02-architecture.md` 的 § 4、§ 10。
5. 在 `docs/account/09-work-packages.md` 确认 WP-04 已完成。未完成则停止并说明。

## 目标

实现四端共用的账号内核基础：加密存储、与账号服务的通信、三种登录方式、证书续期、目录同步、事件循环、在线上报、撤销与停用处理，以及对应的桥接操作。

## 范围

- 包 `account/kernel`。只依赖标准库、`golang.org/x/crypto` 与 `account/wire`。不得引入 tsnet 或数据库。时钟、HTTP 传输、随机数可注入。
- 存储（06 § 3）：加密状态文件、原子替换、损坏文件改名保留、退出登录时的清理范围。
- 接口客户端：请求签名、叶证书指纹固定、时钟偏移校正、`clock_skew` 与 `pow_required` 各重试一次、`device_conflict` 换新标识重试一次、超时与退避。
- 登录与维护（06 § 6）：服务器探测、三种登录方式、证书续期、事件循环、在线上报、撤销、账号停用、离线保持。
- 状态快照（06 § 4）：`rev` 语义、`devices[].status` 的判定顺序、`notices`、`revoked`。`lines` 在本工作包恒为空。
- 包 `account/kernel/bridge`：请求分发与错误码（06 § 2、§ 11）。实现 06 § 5.1、§ 5.2 的全部操作，以及 § 5.3 的 `account.host.set`（本工作包只保存并用于在线上报）和 `account.session.report`。
- 桥接的二进制字段用带填充的标准 Base64，与线格式的 b64u 区分。
- `server/e2e`：用 `httptest` 承载真实服务端处理器，驱动真实内核，覆盖三种登录方式、目录与事件、移除设备、改密后全部登出。

## 不在范围内

- 线路协调、节点控制器、选路、握手（WP-08）。
- 桌面辅助进程与移动端 C ABI 的接入（WP-09）。
- 阶段二、三的操作与快照字段。

## 验收

- `./scripts/run-account-go-checks.sh` 通过，`go -C account test -race ./...` 通过。
- `go -C account list -deps ./kernel/... | grep -c tailscale.com` 输出 0。
- 测试覆盖 06 § 12 表中存储、接口客户端、登录与维护、桥接四行，以及：证书不被信任时返回指纹、固定后只接受该证书；状态未变化时 `account.state` 返回 `unchanged`；并发调用桥接操作互不串扰；离线后 `phase` 不变且 `server.reachable` 为假，恢复后自动同步；被移除后本机账号数据被清除而服务器地址与设备密钥保留。
- 端到端测试通过，且测试日志里检索不到密码、设备私钥与存储密钥。

## 交付

1. 分支 `account/wp-07-kernel-base`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；给 WP-08、WP-09 的注意事项。
