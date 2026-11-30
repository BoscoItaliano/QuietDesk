# WP-39 平台中继限速与用量配额

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-39。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/03-wire-formats.md` 的 § 12，`docs/account/05-server-design.md` 的 § 7，`docs/account/08-security.md` 的 T13 与 § 4，`docs/account/01-requirements.md` 的 R-OPS-06。
3. 阅读现有代码：`relay/server.go` 的电路转发（`connect`、`copyWithIdleBudget`）与数据报转发（`serveDatagramSocket`）、`relay/cmd/quietdesk-relay/main.go`，以及 WP-21、WP-22 的交付记录。
4. 在 `docs/account/09-work-packages.md` 确认 WP-22 已完成。未完成则停止并说明。

## 目标

平台中继按票据限速，并向账号服务上报用量。账号服务支持每账号每日中转流量上限。对应 R-OPS-06。

## 范围

本工作包新增的协议与接口在规范里尚未定义。先按 `docs/account/README.md` 第 8 节的规范变更流程补全 `docs/account/03-wire-formats.md` § 12、`docs/account/04-server-api.md`、`docs/account/05-server-design.md` § 7，再实现。规范至少要写明下列各点。

- 限速语义：票据的 `kbps` 大于 0 时，该票据名下全部电路与数据报租约的转发总速率不超过该值，两个方向分别计量。TCP 电路用令牌桶延迟转发；UDP 超出预算的包直接丢弃并计数。`kbps` 为 0 表示不限。被控端登记的 `host` 票据不限速，限速以 `viewer` 票据为准。
- 中继保持零依赖。
- 用量上报：中继每 60 秒把按票据聚合的用量（持票设备、目标设备、TCP 字节、UDP 字节、时长）推送给账号服务。请求用节点专属的 32 字节用量密钥做 HMAC-SHA256，带时间与随机数防重放。上报失败时在内存里累计并重试，进程退出时尽力上报一次。新增启动参数：上报地址与用量密钥文件。未配置时不上报，行为与此前一致。
- 账号服务：
  - 节点的用量密钥在后台登记节点时生成并显示一次，库里加密保存。
  - 接收上报、按主控账号与日期聚合。
  - 设置：默认限速（`kbps`）、每账号每日中转流量上限（0 为不限）。可按账号覆盖。
  - 签发 `viewer` 票据时写入限速。当日用量超限时拒绝签发并返回 `quota_exceeded`，已建立的电路不受影响。
  - `/admin/relays` 显示各节点当日流量；`/admin/accounts/{id}` 显示该账号近 30 天的中转用量；`/me` 显示本账号当日用量与上限。
- 线路计划：账号服务因配额拒绝签发票据时，该线路不出现在计划里；只剩这一条线路时返回 `quota_exceeded`，内核把原因透传给界面。

## 不在范围内

- 公共 Headscale 的 DERP 流量（无法按账号计量，见 08 § 3）。
- 计费。
- 客户端协议核心的改动。限速对客户端透明。

## 验收

- `go -C relay vet ./...` 与 `go -C relay test -race ./...` 通过，现有测试不改；`go -C relay list -m all` 只列出本模块。
- 中继测试：限速 1000 kbps 的票据在回环上 10 秒内的 TCP 吞吐落在目标的正负 15% 以内；UDP 超限的包被丢弃且计数；同一票据的多条电路共享预算；不限速票据不受影响；用量上报的签名、重放拒绝与失败重试；未配置上报时没有任何出站请求。
- `./scripts/run-account-go-checks.sh` 通过。服务端测试：上报签名错误被拒；按账号与日期聚合；超限后新票据被拒而次日恢复；按账号覆盖生效。
- `./scripts/run-relay-server-checks.sh`、`./scripts/run-relay-client-checks.sh` 的全部模式（含 `--ticket`）通过。
- 扩展 `scripts/run-account-interop-checks.sh`：限速生效时会话仍可建立且画面通道降到 TCP 或低码率而不中断。无法自动化的部分列为未验证项。

## 交付

1. 分支 `account/wp-39-relay-quota`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；新增规范章节的清单；限速实测数据；逐条回答 `docs/account/08-security.md` § 8。
