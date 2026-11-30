# WP-09 内置组网组件接入账号内核

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-09。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/06-kernel.md` 的 § 2、§ 7，`docs/account/02-architecture.md` 的 § 2、§ 3、§ 5。
3. 阅读现有代码：`tailnet/main.go`、`tailnet/internal/node/node.go`、`tailnet/internal/node/bridge.go`、`tailnet/mobile/mobile.go`、`tailnet/integration_test.go`、`scripts/build-tailnet-mobile.sh`、`ios/QuietDeskTailnet/QuietDeskTailnet.h`。
4. 阅读 `docs/account/07-clients.md` § 9 关于构建脚本源码指纹的说明。
5. 在 `docs/account/09-work-packages.md` 确认 WP-08 已完成。未完成则停止并说明。

## 目标

账号内核在四端可运行：桌面端作为 `QuietDeskTailnet --account` 子进程，移动端通过 `qd_account_*` 进程内调用，账号线路节点由 tsnet 实现。现有两个手动节点的行为不变。

## 范围

- `tailnet/go.mod`：用 `replace quietdesk/account => ../account` 引入内核。更新 `go.sum`，保证 `-mod=readonly` 构建通过。
- `tailnet/internal/accountnode`：用 tsnet 与现有 `node.Helper` 实现节点控制器。每条线路一个节点，状态目录 `<内核状态目录>/lines/<线路 ID>/`；主机名取线路配置；`Login` 带预授权密钥时非交互入网，不带时返回经 `node.ValidAuthURL` 校验的登录地址；`Share` 作用于全部运行中的节点；`Open`、`Close` 复用现有回环转接；`Remove` 停止节点并删除状态目录。
- `tailnet/account.go`：`--account --state-dir <目录>` 入口。并发处理 JSON 行请求，响应带同一 `id`，写出互斥；标准输入关闭时停止全部节点并退出。不带 `--account` 时程序行为与基线逐字节一致。
- `tailnet/mobile/account.go`：导出 `qd_account_start`、`qd_account_request`、`qd_account_stop`（06 § 2）。在 `ios/QuietDeskTailnet/QuietDeskTailnet.h` 增加声明。
- `scripts/build-tailnet-mobile.sh`：源码指纹包含 `account/` 下的 Go 文件与 `go.mod`，以及 `tailnet/` 下新增的文件。
- 扩展 `scripts/run-account-headscale-checks.sh`，增加 `--connectivity`：启动真实 Headscale、真实账号服务和多个账号模式子进程，验证连通与隔离。
- 第三方声明：新增依赖时更新 `Resources/Tailnet-Licenses.txt`。

## 不在范围内

- 任何原生应用代码（Swift、Rust、Java）。
- 修改现有节点操作的语义或手动节点的状态目录。

## 验收

- `go -C tailnet test -mod=readonly -tags ts_omit_logtail ./...` 通过，现有测试不改。
- 节点控制器测试用 `tailscale.com/tstest/integration/testcontrol`（设置 `RequireAuthKey`）：带密钥入网到 `Running`；两个控制器之间 `Share` 加 `Open` 后 TCP 与 UDP 往返成功；`Remove` 后状态目录不存在；重启后沿用已有登记不再需要密钥。
- 子进程测试：构建程序到临时目录，以 `--account` 启动，`account.start` 后并发发送 50 个 `account.state`，响应按 `id` 一一对应；关闭标准输入后进程在 3 秒内退出。
- 移动端：对 `qd_account_*` 对应的 Go 函数做启动、请求、停止测试；`./scripts/build-tailnet-mobile.sh macos work/account-tailnet` 成功，产物导出三个新符号（`nm -gU` 检查）。
- 构建：`CGO_ENABLED=0 GOOS=darwin go -C tailnet build -mod=readonly -tags ts_omit_logtail .`，以及 `GOOS=windows GOARCH=amd64` 与 `GOARCH=arm64` 均成功。
- `./scripts/run-account-headscale-checks.sh --connectivity` 通过：同账号两台设备的公共网络线路为 `running`，线路计划含 `line`，经 `account.line.open` 的回显往返成功，并在该线路上完成握手；不同账号的两台设备互相打不开对方地址，各自节点的对端列表里没有对方（AC-07）。
- 在记录里写明账号模式子进程在 0、1、2 条线路运行时的常驻内存。

## 交付

1. 分支 `account/wp-09-tailnet-integration`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；桌面与移动端的调用示例各一段，供 WP-11、WP-14、WP-16、WP-17 直接使用。
