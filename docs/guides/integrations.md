# 组织协助 API 与便携协助包

## 用 API 发起协助请求

组织所有者或管理员用本地账号登录后，在「我的组织 → 产品集成」复制受管设备 ID，选择所需权限并签发限时凭据。密钥只显示一次，应保存在集成后端。通过 HTTPS 在 `Authorization: Bearer <secret>` 请求头传入密钥。下表路径相对于 `/api/v1/integrations/organizations/{organizationId}/devices/{deviceId}`，组织和设备 ID 使用小写 UUID。

| 操作 | 方法及路径 | 权限 | 请求或结果 |
| --- | --- | --- | --- |
| 查询设备 | `GET` 设备路径 | `devices:read` | 返回 `id` 和心跳在线状态 `online` |
| 创建协助请求 | `POST /assistance` | `assist:create` | 将新的 UUID 放在 `Idempotency-Key` 请求头。JSON 正文只含 `reason`，取值为 `connectivity` 或 `guided-review`。返回 `id`、`expiresAt` |
| 查询请求 | `GET /assistance/{id}` | `assist:read` | 返回请求状态及到期时间 |
| 撤销请求 | `DELETE /assistance/{id}` | `assist:revoke` | 返回 `revoked` 状态 |

网络重试时复用同一幂等键和原因。设备保管人在组织控制台批准或拒绝待处理请求。批准后如需远控，由双方在原生 QuietDesk 中发起并完成会话授权。查询和撤销使用创建请求的同一份凭据。凭据有效期为 1 至 60 分钟，请求随凭据到期。每个组织最多有 10 个尚未到期的令牌，已撤销的令牌在原到期时间前仍占名额。

仓库提供 Python 标准库客户端及只接受回环服务器地址的示例。在隔离部署中创建测试组织、分配受管设备并签发临时凭据后，从仓库根目录运行。设置 `ORIGIN` 为回环服务地址，`ORG`、`DEVICE` 为对应 UUID，`MUTATION` 为新 UUID，`REQUEST` 为创建成功后返回的 ID。示例会提示输入密钥。[客户端与示例](../../examples/integration-v1/)

```sh
python3 examples/integration-v1/demo.py "$ORIGIN" "$ORG" "$DEVICE" device
python3 examples/integration-v1/demo.py "$ORIGIN" "$ORG" "$DEVICE" submit "$MUTATION"
python3 examples/integration-v1/demo.py "$ORIGIN" "$ORG" "$DEVICE" status "$REQUEST"
python3 examples/integration-v1/demo.py "$ORIGIN" "$ORG" "$DEVICE" revoke "$REQUEST"
```

## 构建组织专用的便携协助包

从目标账号服务取得组织 UUID 和 `/api/v1/server/info` 返回的服务器 ID，并启用组织范围的临时协助。准备一份 UTF-8 JSON 清单。

| 字段 | 内容 |
| --- | --- |
| `version` | 数字 `1` |
| `organizationId`、`serverId` | 小写组织 UUID、32 位小写服务器 ID |
| `origin` | 指定服务的 HTTPS 来源，省略路径、查询和凭据 |
| `name`、`profile` | 最长 48 个字符的品牌名，以及 `view-only` 或 `view-and-control` |
| `expiresAt` | 清单到期时的 Unix 秒数 |
| `supportURL`、`logoPNG` | 可选 HTTPS 支持链接及 Base64 PNG，图标上限为 256 × 256 像素、24 KiB |

在离线签名环境用 Ed25519 私钥签署清单的原始字节。签名信封包含标准 Base64 编码的 `payload` 和 `signature`。另建信任 JSON，包含同一 `organizationId` 及标准 Base64 编码的 32 字节原始公钥 `publicKey`。构建只读入信封和公开信任材料。分组织构建，每个 Mac 协助应用使用独立 bundle ID。

从仓库根目录执行对应脚本，替换组织文件路径、签名身份和输出目录。Mac 分发还需按实际渠道签名及公证。Windows 将匹配架构的 ZIP 完整解压后启动 `QuietDeskAssist.exe`，保持内核程序和签名清单位于同一目录。[macOS 构建脚本](../../scripts/build-mac-assist.sh) · [Windows 构建脚本](../../scripts/build-windows-assist.sh)

```sh
QUIETDESK_ASSIST_BRAND_MANIFEST=/absolute/path/to/signed-envelope.json \
QUIETDESK_ASSIST_BRAND_TRUST=/absolute/path/to/organization-trust.json \
QUIETDESK_ASSIST_BUNDLE_ID=com.example.support.assist \
QUIETDESK_ASSIST_SIGNING_IDENTITY='Your distribution identity' \
bash scripts/build-mac-assist.sh

QUIETDESK_ASSIST_BRAND_MANIFEST=/absolute/path/to/signed-envelope.json \
QUIETDESK_ASSIST_BRAND_TRUST=/absolute/path/to/organization-trust.json \
QUIETDESK_WINDOWS_ASSIST_DIST_DIR=/absolute/path/to/brand-output \
bash scripts/build-windows-assist.sh x64
```

## 在应用内打开原生协助面板

macOS 使用 Swift 产品 `QuietDeskAssistSDK`，把已核实来源的协助应用 bundle URL 交给 `AssistanceHost`。Windows 使用 Rust crate `quietdesk-assist-sdk`，调用 `AssistanceHost::new` 并传入已解压的 `QuietDeskAssist.exe` 的绝对路径。Windows 的同步调用应在 GUI 事件循环之外执行。

从用户操作调用 `present()` 打开原生面板，通过 `status()` 读取本地状态，调用 `end()` 请求结束本地协助。创建、认领和批准都由参与者在该面板完成。以下命令分别从仓库根目录运行 macOS 和 Windows 示例。[Swift 示例](../../examples/assist-host/) · [Rust 示例](../../windows/assist-sdk/examples/)

```sh
swift run --package-path examples/assist-host assist-host /path/to/QuietDeskAssist.app
```

```powershell
Set-Location windows
cargo run --locked -p quietdesk-assist-sdk --example assist-host -- C:\isolated\QuietDeskAssist.exe
```
