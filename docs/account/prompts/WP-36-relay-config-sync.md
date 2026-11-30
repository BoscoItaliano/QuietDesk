# WP-36 自托管中继配置同步

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-36。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/01-requirements.md` 的 R-LINE-09，`docs/account/04-server-api.md` 的 § 5、§ 8，`docs/account/05-server-design.md` 的 § 3、§ 9，`docs/account/06-kernel.md` 的 § 10。
3. 阅读 `docs/relay.md`，以及现有代码里中继节点设置的保存与使用：`Sources/QuietDesk/RelaySettingsView.swift`、`RelayCertificateStore.swift`、`DeskModel.swift` 的 `relayNodes` 相关逻辑；`ios/QuietDeskMobile/MobileRelayStore.swift`、`MobileRelaySettingsSheet.swift`；`android/app/src/main/java/local/quietdesk/mobile/storage/RelayNodeStore.java`。
4. 阅读 WP-32、WP-33 的交付记录。
5. 在 `docs/account/09-work-packages.md` 确认 WP-33 已完成。未完成则停止并说明。

## 目标

用户在个人中心登记自己的自托管中继节点一次，账号下的 macOS、iOS、Android 设备自动获得这些节点，不再逐台填写地址、接入码和证书指纹。

## 范围

**服务端**

- 迁移：`account_relay_configs`（05 § 3），接入码用主密钥加密。每账号最多 8 个节点。
- `/me/lines` 增加「自托管中继节点」：名称、`tls://` 地址、接入码（64 位十六进制，只写不读）、叶证书 SHA-256 指纹（可空，表示系统信任）。地址格式校验与客户端一致。
- 接口 `GET /relay-configs`（04 § 8）。节点变化时推送 `lines.changed`。
- 账号权限 `personalLines` 为假时不可配置，接口返回空列表。

**内核**

- 收到 `lines.changed` 或全量同步时拉取 `/relay-configs`，写入快照的 `relayConfigs`。退出登录时清除。

**客户端（macOS、iOS、Android）**

- 把 `relayConfigs` 作为只读条目并入现有的中继节点列表，标注「来自账号」。它们可以像手动节点一样被选用、测速、用于被控登记与主控连接。
- 账号节点不写入用户手动节点的存储，接入码只在内存里使用。退出登录或节点被删除后条目消失，引用它的连接记录提示节点不可用。
- 账号节点的证书按下发的指纹固定。指纹为空时走系统信任。
- 账号节点与手动节点地址相同时只显示手动节点。
- 中继总开关、连接策略等现有设置的语义不变。

Windows 应用没有手动中继入口，不在本工作包范围内。

## 不在范围内

- 把自托管中继纳入账号线路计划。它只参与现有的手动中继流程。
- 平台中继（阶段二已完成）。

## 验收

- `./scripts/run-account-go-checks.sh` 通过。服务端测试：增删改与数量上限；另一个账号看不到；接入码在库里是密文且页面不回显；权限关闭后返回空列表。
- 内核测试：`lines.changed` 后快照更新；退出登录后清除。
- `swift build --product QuietDesk` 通过；`./scripts/run-all-checks.sh`、`./scripts/run-relay-connection-checks.sh`、`./scripts/run-relay-client-checks.sh` 通过。
- `scripts/run-account-app-checks.sh` 新增检查：账号节点出现在节点列表且只读；用账号节点完成一次中继连接（真实中继程序，接入码方式）；退出登录后条目消失；与手动节点同地址时不重复。
- `./scripts/build-ios.sh all`、`./scripts/build-android.sh all` 成功；`./scripts/run-mobile-interop-checks.sh` 通过并包含账号节点场景。
- 接入码不出现在日志、UserDefaults、应用私有设置文件里。

## 交付

1. 分支 `account/wp-36-relay-config-sync`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；逐条回答 `docs/account/08-security.md` § 8。
