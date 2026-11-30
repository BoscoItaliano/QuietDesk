# 配对码、连接记录与设备信任

QuietDesk 的地址、名称、画质和设备 ID 用于定位连接。身份验证用手动配对码，或移动控制端首次经宿主批准后取得的每设备凭据。中继接入和设备归属使用各自的本机凭据。连接记录留在设备上，平台各用自己的存储机制。协议边界见 [安全说明](security.md)。

## 桌面

| 平台 | 数据位置与保护 |
| --- | --- |
| macOS | 生产路径 `~/Library/Application Support/QuietDesk/Credentials/`。 `pairing-codes.json` 存主机码、远端记录码及有关的配对密钥，按用途和记录 UUID 区分。其他会话秘密用 `session-secrets.json`，首次审批授权用 `approved-connections.json`。本机 JSON 由当前账户权限保护，目录 `0700`、凭据文件和锁文件 `0600`。同账户进程仍可能读取。隔离 bundle ID 有自己的应用数据目录。 |
| Windows | `%APPDATA%\QuietDesk\settings.json` 保存设置和连接记录。主机码、远端码以当前账户 DPAPI 保护后转成十六进制，应用读取时用 `CryptUnprotectData`。本机为移动设备签发的信任记录另放在 `%LOCALAPPDATA%\QuietDesk\approved-connections\`，按授权 ID 存储，密钥也经 DPAPI。 |

macOS 的本机文件方案替换了早期配对码使用的登录钥匙串。原钥匙串项目保留，由用户在本机手动补录。主机缺码时共享待配置，显示、复制和自动共享不会代替用户生成。原码可在共享页保存后继续使用。明确生成新主机码后，旧手动码无法再认证该主机。控制端打开旧记录时可补录原码，配对成功后再保存到对应记录。地址、端口、别名和画质等元数据继续使用。实现见 [KeyStore.swift](../Sources/QuietDesk/KeyStore.swift)、[AppDataLocation.swift](../Sources/QuietDesk/AppDataLocation.swift)、[Windows 设置](../windows/app/src/win/settings.rs) 与 [Windows 授权记录](../windows/app/src/win/approved_connections.rs)。

macOS 文件写入用同目录私有临时文件、写入后同步与原子替换，独立锁协调并发。检查异常路径、链接、所有者和文件格式。损坏、未知版本或不安全路径会产生错误并保留原文件。恢复时根据提示先备份受影响的凭据文件，再补录所需的码。维护或导出诊断时避免包含凭据目录。

## 移动端

| 平台 | 元数据 | 手动码和已批准的设备凭据 |
| --- | --- | --- |
| iOS/iPadOS | 应用容器中 Application Support 下的 `QuietDeskMobile/devices.json` 保存记录、稳定本机 ID 和选项标记。 | 默认应用 Keychain 的 generic password，服务名 `local.quietdesk.mobile.pairing`。授权凭据用其 `.approved-connections` 服务。记录 UUID 为账户，`kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly` 限定本机首次解锁后读取。 |
| Android | 应用私有文件 `files/devices.json` 和对应选项。应用配置关闭备份并声明数据抽取规则。 | `AndroidKeyStore` 生成 256 位 AES 密钥（`quietdesk_pairing_aes_v1`）。`AES/GCM/NoPadding` 使用 12 字节 IV、128 位认证标签。私有 `quietdesk_encrypted_secrets` 存放编码后的密文，手动码和批准记录各有独立键。硬件保护程度取决于设备。 |

Android 共享端的本机配对码及中继 owner key 也走本机安全存储。实现见 [iOS 本机存储](../ios/QuietDeskMobile/MobileCredentialStore.swift)、[Android 凭据存储](../android/app/src/main/java/local/quietdesk/mobile/storage/SecureCredentialStore.java) 和 [Android 设备记录](../android/app/src/main/java/local/quietdesk/mobile/storage/DeviceRecordStore.java)。

## 首次连接审批与撤销

移动端可对 macOS 或 Windows 宿主选择申请授权。独立的审批会话做临时密钥交换，双方核对屏幕上同一个八位校验号，再分别确认。宿主先持久化随机的设备授权 ID 与专用 PSK，再返回加密的授权凭据。移动端收到凭据且本地确认后，按该设备记录保存，并重新开启 TCP 路由做专用 PSK 的正常桌面握手。后续以授权 ID 选择凭据。审批会话本身不承载桌面画面或输入。

删除移动端设备记录会清理该记录的本机凭据。宿主信任列表可以单独撤销授权，使以该 ID 发起的后续握手失效。手动码原有连接方式继续可用。Android 被控端当前以共享配对码为入口。协议与界面实现见 [Swift 审批](../Sources/QuietDeskCore/ConnectionApproval.swift)、[Rust 审批](../windows/core/src/pairing_approval.rs) 和 [移动端实施状态](mobile-plan.md)。

## QuietDesk 账号状态

账号内核以本机生成的 32 字节存储密钥加密 `kernel.state`。该文件含设备私钥、证书、经过确认的服务器信息、账号线路状态及目录缓存。会话临时凭据留在内存。

| 平台 | 存储密钥 | 内核目录 |
| --- | --- | --- |
| macOS | 私有凭据文件 `Credentials/session-secrets.json` 中的 `account.kernel.storage`，由本机账户文件权限保护 | `~/Library/Application Support/QuietDesk/Account/` |
| Windows | `settings.json` 的账号存储字段，由当前 Windows 账户 DPAPI 保护 | `%LOCALAPPDATA%\QuietDesk\Account\` |
| iOS / iPadOS | 应用自己的 `local.quietdesk.mobile.account` Keychain 项，首次解锁后仅限本机 | 应用容器下的 `Application Support/QuietDeskMobile/Account/` |
| Android | 应用私有首选项中的加密值，由 AndroidKeyStore 密钥保护 | 应用私有的 `files/account/` |

退出账号会清理账号状态和账号节点。手动连接数据继续留在原存储中。存储密钥丢失且无法解密时，内核保留旧密文，设备需重新登录。导出诊断时应排除账号目录和存储密钥。 [账号登录与退出](account.md#退出和移除设备)

## 验证边界

[scripts/run-credential-checks.sh](../scripts/run-credential-checks.sh) 与 [首次审批检查](../scripts/run-connection-approval-checks.sh) 检查合成凭据、临时文件、权限与并发落盘、审批及撤销。移动端互通使用测试存储或桥接夹具。物理设备的系统 Keychain / Keystore 数据在重签、升级、首次解锁和重新安装后的行为，以及真实双端审批和拒绝，需要用独立测试记录验收。
