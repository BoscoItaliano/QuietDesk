# WP-33 账号内核：个人线路

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-33。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/06-kernel.md` 的 § 4、§ 5.3、§ 7、§ 8、§ 10，`docs/account/04-server-api.md` 的 § 6，`docs/account/02-architecture.md` 的 § 5、§ 6。
3. 阅读 `tailnet/internal/node/node.go` 的 `ValidAuthURL` 与 `NormalizedControlURL`，以及 WP-09 完成的 `tailnet/internal/accountnode`。
4. 阅读 WP-08、WP-09、WP-32 的交付记录。
5. 在 `docs/account/09-work-packages.md` 确认 WP-08、WP-32 已完成。未完成则停止并说明。

## 目标

账号内核托管个人线路：三种接入方式的入网、网页登录、优先级、到期提醒。个人线路参与同账号选路。

## 范围

- 线路协调循环处理 `headscale` 与 `tailscale` 线路：`managed` 与 `shared_key` 自动入网；`interactive` 等待用户触发。
- 操作 `account.line.login {"line"}`：对 `interactive` 线路调用节点控制器的网页登录，把校验过的登录地址写入 `lines[].authURL`，状态为 `needsLogin`。登录完成后清空 `authURL`。对非 `interactive` 线路返回 `invalid`。
- 登录地址必须属于该线路的控制服务器（官方 Tailscale 只允许其登录域名），校验规则与 `ValidAuthURL` 一致。不合规的地址不写入快照，状态为 `error` 并给出说明。
- 个人线路节点的主机名为 `quietdesk-` 加规范化后的设备名。
- 线路配置变化：控制服务器地址变化时移除旧节点并重新创建；线路被删除或停用时注销并移除节点。
- 节点上线或地址变化时调用 `/lines/{id}/node`。
- 选路：个人线路按 `priority` 排在公共网络之前。对端不在该线路的网络视图里时省略。
- `shared_key` 凭据即将到期（服务端下发的到期时间在 7 天内）时加入 `lineExpiring` 通知。
- 快照的 `lines` 对个人线路给出准确的 `state` 与中文 `message`：等待网页登录、等待管理员批准设备、密钥无效或已过期、控制服务器不可达。
- `tailnet/internal/accountnode`：确认网页登录路径在 tsnet 节点上可用，必要时补齐。

## 不在范围内

- 原生层界面（WP-34、WP-35）。
- 中继配置同步（WP-36）。

## 验收

- `./scripts/run-account-go-checks.sh` 通过；`go -C tailnet test -mod=readonly -tags ts_omit_logtail ./...` 通过。
- 内核测试（假节点控制器、注入时钟）：三种接入方式各自的入网流程；`interactive` 线路未触发时不入网；不合规的登录地址被拒；线路地址变化后旧节点被移除；选路顺序为个人线路在前；到期提醒只出现一次且可关闭；权限关闭后线路停止。
- `tailnet` 测试（`testcontrol`）：网页登录路径返回属于控制服务器的地址，完成授权后到 `Running`；带密钥的入网路径仍通过。
- `server/e2e`：账号配置 `shared_key` 线路后，两台设备的内核都出现该线路并入网（假节点控制器），线路计划里它排在公共网络之前。

## 交付

1. 分支 `account/wp-33-kernel-personal-lines`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；给 WP-34、WP-35 的调用示例。
