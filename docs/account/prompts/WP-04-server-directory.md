# WP-04 服务端目录、在线状态与事件

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-04。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/04-server-api.md` 的 § 4、§ 5，`docs/account/05-server-design.md` 的 § 2、§ 3。
3. 阅读 `docs/account/01-requirements.md` 的 § 3 和 R-SAME-05。
4. 在 `docs/account/09-work-packages.md` 确认 WP-03 已完成。未完成则停止并说明。

## 目标

账号服务提供设备目录、在线状态上报和事件长轮询。WP-03 里产生的事件真正投递到设备。

## 范围

- `internal/presence`：内存在线表，90 秒无上报即离线；按账号维护目录版本号；定期把最后在线时间与来源 IP 写回 `devices`。校验上报内容：`lan` 最多 4 项且为单播地址，端口范围，能力标记格式。
- 目录生成（04 § 4）：只含本账号未撤销设备；离线设备省略易变字段；`lines` 取 `device_nodes` 中已核实的地址（由 WP-05 写入，本工作包只读）。
- `internal/events`：事件表、长轮询、24 小时保留与清理、游标过旧时返回 `reset`。实现 WP-03 定义的事件投递接口并替换占位实现。
- 接口：`GET /devices`、`POST /presence`、`GET /events`、`POST /audit/sessions`。
- 状态变化（含离线转在线、上报内容变化、到期转离线）时目录版本号加一并投递 `directory.changed`。
- 服务优雅停止时让等待中的长轮询立即返回。

## 不在范围内

- 线路、Headscale、会话牵线、网页。
- 阶段二的 `relay` 与 `idConnect` 字段只需按规范原样透传已上报的值，不做业务判断。

## 验收

- `./scripts/run-account-go-checks.sh` 通过。
- 测试覆盖：有事件时长轮询立即返回，无事件时等待到期返回空列表；首次调用不带游标；游标过旧返回 `reset`；事件只投递给应接收的设备（04 § 5 的"接收者"列）；注入时钟下的在线、离线转换各触发一次 `directory.changed`；被撤销设备不出现在目录；两个账号互相看不到对方设备与局域网地址；上报内容不合法返回 `bad_request`。
- 并发测试：100 个设备同时长轮询与上报，`go test -race` 通过。
- 移除设备的端到端测试：设备 A 移除设备 B 后，B 的长轮询在 2 秒内收到 `device.revoked`，B 的下一个请求返回 `device_revoked`。

## 交付

1. 分支 `account/wp-04-server-directory`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；给 WP-07 的注意事项。
