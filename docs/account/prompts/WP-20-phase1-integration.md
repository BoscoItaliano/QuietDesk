# WP-20 阶段一联调、互通检查与用户文档

你是 QuietDesk 账号体系的实施工程师。QuietDesk 是原生跨平台远程桌面，仓库根目录即当前工作目录。本任务只完成工作包 WP-20。

## 开始前

1. 完整阅读 `AGENTS.md` 和 `docs/account/README.md`。后者的"7. 通用约束"对本任务全部生效。
2. 完整阅读 `docs/account/01-requirements.md`、`docs/account/02-architecture.md`、`docs/account/08-security.md`。
3. 阅读 `docs/account/09-work-packages.md` 的状态表与全部备注，以及 `BUILD-AND-CHECKS.md` 里 WP-01 至 WP-19 的记录。
4. 在状态表确认 WP-12、WP-13、WP-14、WP-16、WP-17、WP-18、WP-19 已完成。未完成则停止并说明。

## 目标

确认阶段一作为一个整体可用：补齐跨组件的互通检查，逐条核对验收场景，修复联调中发现的缺陷，并交付面向用户的文档。

## 范围

- `scripts/run-account-interop-checks.sh`：在临时目录启动真实账号服务（公共网络用真实 Headscale，取不到时用假实现并标注）与多个真实内核，覆盖：
  - Swift 被控与 Swift 主控、Swift 被控与 Rust 主控、Rust 被控与 Swift 主控的同账号握手与会话建立。
  - 经 `lan` 与 `line` 两种线路。
  - AC-02、AC-03、AC-04、AC-05、AC-06、AC-07、AC-11 的自动化检查。AC-06 用仓库基线提交构建的被控夹具或等效的"不识别 `QDPX`"夹具。
- 逐条核对 01 § 11 的 AC-01 至 AC-07、AC-11、AC-12，列出证据：自动化检查名、模拟器走查或"需真机"。
- 缺陷修复：联调发现的问题在本工作包修复，每个修复单独提交。超出范围或涉及产品决策的问题记录到状态表备注，不擅自处理。
- 安全复查：对照 08 § 2 的 T1 至 T18，逐条写明落实位置或缺口。对握手实现做一次独立复查（校验顺序、失败路径、日志）。
- 四端完整构建：macOS Universal、Windows x64 与 arm64、iOS 模拟器与未签名 IPA、Android APK、中继与账号服务。
- 用户文档（中文，风格与现有 `docs/` 一致，截图用合成数据并标注）：
  - 新增 `docs/account.md`：账号是什么、登录的三种方式、我的设备、同账号直连、账号线路、退出与移除设备、常见问题。
  - 更新 `docs/usage.md`、`docs/mobile.md`、`docs/windows.md`、`docs/tailscale.md`、`docs/security.md`（增加账号体系一节，内容取自 08 § 3、§ 7）、`docs/local-credentials.md`（存储密钥与内核状态）、`docs/development.md`（新模块、脚本、构建参数）、`README.md` 与 `README.en.md`（简述与链接）。
- 把 `scripts/run-account-interop-checks.sh` 接入持续集成工作流。

## 不在范围内

- 阶段二及以后的功能。
- 无关的重构与界面调整。

## 验收

- `./scripts/run-all-checks.sh`、`./scripts/run-account-go-checks.sh`、`./scripts/run-account-headscale-checks.sh --connectivity`、`./scripts/run-account-exchange-checks.sh`、`./scripts/run-account-app-checks.sh`、`./scripts/run-account-interop-checks.sh`、`./scripts/run-mobile-interop-checks.sh`、`./scripts/run-windows-interop-checks.sh` 全部通过。
- Rust：`cargo fmt --check`、三个目标的 Clippy、`cargo test --locked -p quietdesk-core` 通过。
- 四端构建产物的既有校验全部通过（架构、签名、对齐、清单），版本号与 `version.json` 一致。
- 文档里的本地链接与锚点全部有效（写一个一次性脚本检查并在记录里给出结果）。
- 记录里有一张验收场景对照表，每条 AC 标明：自动化通过、模拟环境通过或需真机。

## 交付

1. 分支 `account/wp-20-phase1-integration`。按通用约束 7.5 提交，验证后合并进本地 `main`，不推送。
2. 更新 `docs/account/09-work-packages.md` 状态表，并在 `BUILD-AND-CHECKS.md` 顶部追加记录。
3. 最终汇报包含：改动文件清单；每条验收的命令与结果；未验证项及原因；规范变更（如有）；验收场景对照表；安全复查结论；真机待验清单；建议在阶段二之前处理的遗留问题。
