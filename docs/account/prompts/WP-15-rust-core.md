# WP-15 Rust 协议核心：握手搬运与凭据作用域

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-15。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 完整阅读 `docs/account/03-wire-formats.md` 的 § 8 至 § 11，`docs/account/07-clients.md` 的 § 1、§ 5。
3. 阅读 `docs/account/06-kernel.md` 的 § 5.3、§ 5.4，了解桥接操作的 JSON 形状。
4. 阅读现有代码：`windows/core/src/pairing_approval.rs`、`tls.rs`、`tailnet.rs`、`port_mapping.rs`、`lib.rs`，`windows/core/tests/loopback.rs`，以及 `scripts/run-windows-interop-checks.sh`。
5. 本工作包只依赖规范文档，不依赖其他工作包的代码。

## 目标

Rust 协议核心支持账号握手的帧搬运、新的入口路由、会话凭据作用域和 `qd:` 地址。Windows 与 Android 共用这些代码。不实现任何握手密码学。

## 范围

- `src/account.rs`：`qd:` 地址的解析、规范化与显示；`AccountBridge` 特征（发送一条桥接请求并返回 JSON，可跨线程使用）；线路计划、握手结果、`decision`、凭据类型，字段与 06 § 5.3、§ 5.4 一致。二进制字段是带填充的标准 Base64。
- `src/account_exchange.rs`：
  - 主控：在任意 `AsyncRead + AsyncWrite` 流上发送前缀 `QDPX\x01`，按 03 § 9.1 分帧并在流与内核桥之间搬运，返回凭据或带原因的失败。区分"收到 `H1` 之前失败"与"握手得出结论"。
  - 被控：在已消费前缀的流上服务一次握手。内核返回 `decision` 时交给调用方决定，再完成最后一帧。
  - 超时按 03 § 9.1 第 5 条。帧长度越界或内核桥报错时关闭流。
- `src/pairing_approval.rs`：`Incoming` 增加 `Exchange`，`classify` 识别 `QDPX\x01`。其余路由的行为不变。
- `src/tls.rs`：凭据作用域类型。主控侧新增带凭据前缀的端口映射连接：先发 `QDPT\x01` 与凭据 ID，PSK 与标识按 03 § 10 派生。可在已有的 TCP 流上进行，以便经线路转接。`Acceptor::new_trusted` 的角色集合不变。
- `src/port_mapping.rs`：主控端可用 `full` 作用域凭据建立映射通道。
- 主控侧现有的受信任连接函数已支持凭据 ID，确认它们可用于会话凭据，必要时只做最小调整。
- 测试：模块内单元测试；`tests/loopback.rs` 增加握手搬运回环（假内核桥返回固定字节）；`scripts/run-windows-interop-checks.sh` 与对应的 Swift 夹具增加 Swift 与 Rust 双向的握手搬运和 `full` 作用域通道互通。若 WP-10 尚未完成，互通部分先以 Rust 自环覆盖，并在状态表备注里写明待补。

## 不在范围内

- `windows/app` 与 `android/` 下的应用代码。现有调用点只做保持编译所需的最小适配。
- Rust 被控端的端口映射与文件传输服务。
- 中继票据（WP-25）。

## 验收

- `(cd windows && cargo fmt --check)` 与 `(cd windows && cargo clippy --locked --all-targets -- -D warnings)` 通过。
- `(cd windows && cargo test --locked -p quietdesk-core)` 通过，新增测试至少覆盖：前缀与分帧边界；四帧顺序；各超时；主控在 `H1` 前失败与握手结论的区分；被控的放行与拒绝；`classify` 对四种入口的判定；带凭据前缀的端口映射连接与错误凭据被拒。
- `./scripts/run-windows-interop-checks.sh` 通过，原有项数不减少。
- 交叉目标的 Clippy 通过：`x86_64-pc-windows-gnullvm`、`aarch64-pc-windows-gnullvm`（先 `source scripts/windows-toolchain.sh`），以及 `aarch64-linux-android`（先 `source scripts/android-toolchain.sh`）。环境缺失时列为未验证项。
- 未新增依赖。若确需新增，运行 `python3 scripts/check-cargo-lock-age.py` 并在记录里说明。

## 交付

1. 分支 `account/wp-15-rust-core`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；公开接口清单与用法示例，供 WP-16、WP-17、WP-18 使用。
