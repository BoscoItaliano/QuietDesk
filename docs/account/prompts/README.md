# 实施提示词

[返回索引](../README.md) · [工作包与进度](../09-work-packages.md)

本目录每个文件是一个工作包的完整提示词。把文件全文复制给实施代理即可，代理需要能读写本仓库并运行命令。

## 怎么用

1. 按 [09-work-packages.md](../09-work-packages.md) 的状态表选一个依赖都已完成的工作包。
2. 新开一个代理会话，工作目录设为仓库根目录，粘贴对应文件的全文。也可以只发一句：`请阅读并严格执行 docs/account/prompts/WP-01-wire.md`。
3. 代理完成后会更新状态表、追加 [BUILD-AND-CHECKS.md](../../../BUILD-AND-CHECKS.md) 记录，并把分支合并进本地 `main`。它不会推送。
4. 查看代理的最终汇报，重点看"未验证项"和"规范变更"。有规范变更时先确认再开始后续工作包。
5. 并行时给每个代理一个独立的 Git 工作树，合并时逐个进行。

## 顺序

同一行内的工作包可以并行。

| 步骤 | 工作包 | 说明 |
| --- | --- | --- |
| 1 | [WP-01](WP-01-wire.md)、[WP-10](WP-10-swift-core.md)、[WP-15](WP-15-rust-core.md) | 线格式库；两套协议核心只依赖规范 |
| 2 | [WP-02](WP-02-server-skeleton.md) | |
| 3 | [WP-03](WP-03-server-auth.md) | |
| 4 | [WP-04](WP-04-server-directory.md)、[WP-05](WP-05-server-headscale.md) | |
| 5 | [WP-06](WP-06-web-console.md)、[WP-07](WP-07-kernel-base.md) | |
| 6 | [WP-08](WP-08-kernel-lines-qdax.md)、[WP-19](WP-19-deploy-ci.md) | |
| 7 | [WP-09](WP-09-tailnet-integration.md) | 完成后可在命令行演示登录、入网与握手 |
| 8 | [WP-11](WP-11-macos-account.md)、[WP-14](WP-14-ios.md)、[WP-16](WP-16-android-viewer.md)、[WP-17](WP-17-windows.md) | |
| 9 | [WP-12](WP-12-macos-viewer.md)、[WP-13](WP-13-macos-host.md)、[WP-18](WP-18-android-host.md) | WP-12 与 WP-13 都改 `DeskModel.swift`，建议先后进行 |
| 10 | [WP-20](WP-20-phase1-integration.md) | 阶段一收尾 |
| 11 | [WP-21](WP-21-relay-ticket.md) | 只依赖 WP-01，可在步骤 1 之后任何时候提前进行 |
| 12 | [WP-22](WP-22-server-sessions.md)、[WP-24](WP-24-swift-relay-ticket.md)、[WP-25](WP-25-rust-relay-ticket.md) | |
| 13 | [WP-23](WP-23-kernel-idconnect.md)、[WP-30](WP-30-console-phase2.md) | |
| 14 | [WP-26](WP-26-macos-idconnect.md)、[WP-27](WP-27-ios-idconnect.md)、[WP-28](WP-28-android-idconnect.md)、[WP-29](WP-29-windows-idconnect.md) | |
| 15 | [WP-31](WP-31-phase2-integration.md) | 阶段二收尾 |
| 16 | [WP-32](WP-32-server-personal-lines.md) | |
| 17 | [WP-33](WP-33-kernel-personal-lines.md) | |
| 18 | [WP-34](WP-34-apple-lines-ui.md)、[WP-35](WP-35-rust-lines-ui.md)、[WP-36](WP-36-relay-config-sync.md) | |
| 19 | [WP-37](WP-37-phase3-integration.md) | 阶段三收尾 |
| 20 | [WP-38](WP-38-abuse-console.md)、[WP-39](WP-39-relay-quota.md)、[WP-40](WP-40-account-security.md)、[WP-42](WP-42-scale-ops.md) | |
| 21 | [WP-41](WP-41-host-policy.md) | 用到 WP-38 的举报接口 |
| 22 | [WP-43](WP-43-phase4-integration.md) | 阶段四收尾 |

## 每份提示词的结构

- **开始前**：必读文档与依赖确认。
- **目标**：这个工作包交付什么。
- **范围**：要做的事，带文件落点。
- **不在范围内**：明确不做的事，防止越界。
- **验收**：必须运行的命令和必须成立的行为。
- **交付**：分支、提交、合并、登记和汇报格式。

## 代理卡住时

- 依赖未完成：代理会停下并说明。先完成依赖。
- 规范有误或有缺口：代理按 [README § 8](../README.md#8-规范变更流程) 先改规范再改代码，并在状态表备注里写明。
- 需要真机、真实账号或外网才能验证：代理会在汇报里列为未验证项。这些留到阶段联调或由你在真机上确认。
- 涉及已确认的产品决策：代理必须停下来问你。
