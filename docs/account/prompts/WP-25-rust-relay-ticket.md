# WP-25 Rust 协议核心：中继票据凭据

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-25。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 阅读 `docs/account/03-wire-formats.md` 的 § 12，`docs/account/06-kernel.md` 的 § 9.2 中 `relay.*` 操作，`docs/account/02-architecture.md` 的 § 6。
3. 阅读现有代码：`windows/core/src/relay.rs`（`RelayMessage`、`RelayViewerConfig`、`RelayViewerBridge`、`RelayHostConfig`、`RelayHostRegistration`、`connect_relay_tls`、`inspect_relay_node`）、`android/rust-jni/src/host_bridge.rs` 与 `lib.rs` 里对它们的使用。
4. 在 `docs/account/09-work-packages.md` 确认 WP-15、WP-21 已完成。未完成则停止并说明。

## 目标

Rust 中继客户端可以用账号服务签发的票据接入平台中继，主控桥与被控登记都支持。接入码方式的行为不变。

## 范围

- `RelayMessage` 增加可选字段 `ticket`，省略时不序列化。
- 接入凭据类型：接入码，或票据提供者（可跨线程调用的回调，每次新建到节点的连接时取当前有效票据）。`RelayViewerConfig`、`RelayHostConfig`、`inspect_relay_node` 使用该类型。现有调用点（Android）改为显式的接入码变体，行为不变。
- 被控登记：`register`、每次 `accept` 和重连都取票据。票据方式下仍发送 32 字节的 `owner_key`。
- 主控桥：`connect`、`datagram`、节点信息查询都取票据，包括会话中途新开的通道。
- 证书信任：支持只凭叶证书 SHA-256 指纹固定。指纹为空时走系统信任。现有的按证书固定方式不变。
- 节点能力不含 `ticket` 时，票据方式立即失败并给出明确错误。
- 确认账号握手可在主控桥的本机端口上进行，并补一个测试。
- 测试：模块内与 `tests/loopback.rs`。需要真实中继时，用 `go -C relay build` 的程序并以票据公钥启动，票据用固定向量或测试内的 Ed25519 签发（OpenSSL 已是依赖）。

## 不在范围内

- 应用层代码（WP-28、WP-29）。
- 新增依赖。

## 验收

- `(cd windows && cargo fmt --check)`、`(cd windows && cargo clippy --locked --all-targets -- -D warnings)` 通过。
- `(cd windows && cargo test --locked -p quietdesk-core)` 通过，新增测试覆盖：票据登记与接受电路；票据主控桥建立控制通道与 UDP 租约；票据过期后新连接取到新票据并成功；目标不符被拒；指纹不符拒绝连接；节点无 `ticket` 能力时报错；接入码方式的现有测试不改且通过。
- `./scripts/run-mobile-interop-checks.sh` 与 `./scripts/run-windows-interop-checks.sh` 通过，原有项数不减少。
- `source scripts/android-toolchain.sh` 后对 `aarch64-linux-android` 的 Clippy 通过；`source scripts/windows-toolchain.sh` 后对两个 Windows 目标的 Clippy 通过。环境缺失时列为未验证项。

## 交付

1. 分支 `account/wp-25-rust-relay-ticket`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；公开接口清单与用法示例，供 WP-28、WP-29 使用。
