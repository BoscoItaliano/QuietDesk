# WP-03 服务端认证与设备接口

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-03。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/04-server-api.md` 的 § 1、§ 3、§ 8、§ 9、§ 10，`docs/account/05-server-design.md` 的 § 3、§ 4、§ 10。
3. 阅读 `docs/account/03-wire-formats.md` 的 § 4 至 § 6，`docs/account/08-security.md` 的 § 2、§ 4。
4. 阅读 `docs/account/01-requirements.md` 的 § 2、§ 3。
5. 在 `docs/account/09-work-packages.md` 确认 WP-02 已完成。未完成则停止并说明。

## 目标

账号服务具备账号、认证和设备登记能力：三种登录方式的设备接口、设备证书签发与续期、设备改名与移除，以及供网页使用的注册、邮箱验证、找回密码、两步验证服务层。

## 范围

- `internal/accounts`：用户名、邮箱、密码规则（R-ACC-02、R-ACC-03，含内置弱密码表）；三种注册方式；邀请码；邮箱验证与找回密码；账号禁用与删除；改密或重置后撤销全部设备与网页会话。这些以服务层函数提供，网页处理器在 WP-06。
- `internal/mail`：SMTP 发送与"写入日志"两种实现。验证邮件与重置邮件模板。
- `internal/auth`：Argon2id（参数见 05 § 4）；TOTP 与恢复码；工作量证明的签发与校验，`POST /api/v1/pow/challenge`；请求签名中间件，含引导规则与随机数去重。
- `internal/devices`：登记规则（04 § 3 的四条）、设备 ID 分配、证书签发与续期、改名、撤销、最低客户端版本检查。
- 接口（04 § 3、§ 4、§ 8）：`/auth/login`、`/auth/enroll`、`/auth/device-code`、`/auth/device-code/poll`、`/device/cert`、`PATCH /devices/{uuid}`、`DELETE /devices/{uuid}`、`/enroll/tokens`、`/enroll/device-code/{userCode}` 及其 `approve`、`/web/link`（只签发令牌，页面在 WP-06）。
- 事件：定义事件投递接口并在登记、撤销、改密处调用。本工作包提供只记录不投递的实现，真实实现在 WP-04。
- 限流与登录退避按 04 § 10。响应不区分用户名不存在与密码错误。
- 命令行：`admin create`、`admin reset-password`，密码从标准输入读取。
- 审计：登录成功与失败、设备登记与撤销、改密、管理员命令。
- `server/internal/testclient`：用 `account/wire` 签名的测试客户端，供后续工作包复用。

## 不在范围内

- 目录、在线状态、事件投递、线路、网页。
- 注册与找回密码的 JSON 接口。规范规定它们只在网页提供。

## 验收

- `./scripts/run-account-go-checks.sh` 通过。
- 接口测试覆盖 04 § 3 表中每个接口的成功路径和每个特有错误，以及：签名错误、时间偏差返回 `clock_skew` 并带服务器时间、随机数重放被拒、已撤销设备返回 `device_revoked`、同一 `uuid` 同公钥重登沿用设备 ID、不同公钥返回 `device_conflict`、设备数超限、登录链接只能用一次、设备码的确认与拒绝与过期、`pow_required` 带新挑战。
- 行为测试覆盖：登录失败的指数退避；邮箱验证码 5 次后作废；改密后设备与网页会话全部失效；TOTP 同一时间步不可重用；恢复码用后作废。
- 日志检查：跑完测试后在日志输出里检索不到密码、验证码、令牌和私钥。把检索命令写进汇报。

## 交付

1. 分支 `account/wp-03-server-auth`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；逐条回答 `docs/account/08-security.md` § 8。
