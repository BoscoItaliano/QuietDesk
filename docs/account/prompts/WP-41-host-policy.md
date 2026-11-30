# WP-41 被控端黑白名单与策略下发

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-41。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/06-kernel.md` 的 § 9，`docs/account/03-wire-formats.md` 的 § 9.4，`docs/account/04-server-api.md` 的 § 2，`docs/account/07-clients.md` 的 § 3、§ 6、§ 7、§ 8，`docs/account/01-requirements.md` 的 § 6、R-ADM-06、R-OPS-05。
3. 阅读 WP-23、WP-26、WP-28、WP-29、WP-38 的交付记录。
4. 在 `docs/account/09-work-packages.md` 确认 WP-31、WP-38 已完成。未完成则停止并说明。

## 目标

被控端可以按账号或设备 ID 设置黑名单与白名单；管理员可以下发 ID 连接的最低安全策略；被控端可以举报来访者。

## 范围

本工作包新增的状态、操作与策略字段在规范里尚未定义。先按 `docs/account/README.md` 第 8 节的规范变更流程补全 `docs/account/06-kernel.md` § 9、`docs/account/03-wire-formats.md` § 9.4、`docs/account/04-server-api.md` § 2、`docs/account/07-clients.md`，再实现。

**账号内核**

- 名单：黑名单与白名单各自包含若干账号 ID 或设备 ID，上限各 200 项，带备注名与加入时间，存于加密状态文件。
- 模式：不使用名单、仅黑名单、仅白名单。白名单模式下只有名单内的账号或设备可以通过验证码握手。
- 校验位置：验证码模式握手里，在锁定检查之前。命中拒绝时原因为 `not_allowed`，不计入锁定计数。名单不影响同账号直连。
- 新操作：读取与修改名单、切换模式、从最近的来访记录一键加入黑名单。快照里给出最近 20 条来访记录（对方账号名、设备名、设备 ID、时间、结果）。
- 策略下发：服务信息的 `policy` 增加 ID 连接策略（允许的验证码形态下限、是否允许"手动"更新、是否允许固定密码、固定密码最短长度）。内核把本机设置约束在策略之内，并在快照里标出被策略禁用的选项及原因。策略变更（`policy.changed`）后立即生效，不符合策略的现有设置自动调整为最接近的合规值，并加入一条通知。
- 举报：调用 WP-38 的 `report.submit`。

**账号服务**

- `/admin/settings` 增加上述 ID 连接策略的设置项。

**macOS、Windows、Android 被控端**

- ID 连接设置里增加名单管理：模式选择、名单的查看、添加（输入设备 ID 或从来访记录选择）、删除。
- 被策略禁用的选项置灰并显示原因。
- 确认面板与来访记录里提供「加入黑名单」与「举报」。举报需选择原因并二次确认。
- 三个平台分别提交。

## 不在范围内

- 同账号直连的名单。
- 主控端界面。iOS 不涉及。
- 自动封禁。

## 验收

- `./scripts/run-account-go-checks.sh` 通过，`go -C account test -race ./...` 通过。
- 内核测试：三种模式下的握手结果；名单命中不增加锁定计数；名单上限；策略收紧后设置被自动调整且有通知；策略放宽后不自动改回；被禁用选项的标记；举报的提交。
- `server/e2e`：策略变更后两个内核实例在数秒内反映新策略。
- macOS：`swift build --product QuietDesk`、`./scripts/run-all-checks.sh`、`./scripts/run-account-app-checks.sh` 通过，新增检查覆盖名单模式与策略禁用。
- Windows：`cargo fmt --check`、三个目标的 Clippy、`cargo test --locked -p quietdesk-core`、`./scripts/build-windows.sh all`、`./scripts/run-windows-interop-checks.sh` 通过。
- Android：`./scripts/build-android.sh all`、`./scripts/run-mobile-interop-checks.sh` 通过。
- 预览构建与模拟器走查并截图：名单管理、策略禁用的选项、确认面板里的新入口。

## 交付

1. 分支 `account/wp-41-host-policy`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；新增规范章节的清单；逐条回答 `docs/account/08-security.md` § 8；截图路径。
