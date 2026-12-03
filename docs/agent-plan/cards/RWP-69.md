# RWP-69 基础路线完整性与发布候选验收

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　质量 agent。**前置**　[RWP-17](RWP-17.md)、[RWP-29](RWP-29.md)、[RWP-41](RWP-41.md)、[RWP-43](RWP-43.md)、[RWP-44](RWP-44.md)、[RWP-45](RWP-45.md)、[RWP-46](RWP-46.md)、[RWP-54](RWP-54.md)、[RWP-64](RWP-64.md)、[RWP-66](RWP-66.md)、[RWP-67](RWP-67.md)、[RWP-68](RWP-68.md)。

**仓库入口**　`scripts/run-all-checks.sh`、`.github/workflows/ci.yml`、`.github/workflows/release.yml`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 按角色和方向从实际通告、端到端结果及物理设备证据生成能力表。
2. 审计迁移、签名、安装器、Universal 与源码包，列出每个未覆盖的 SKU/OS 条件。

## 专项验收

1. 01–68 均有可追溯结果或明确受阻记录；受阻能力不进入已交付清单。
2. 表中逐项区分已实现、已实机证实和无系统入口；发布候选、外部发布分别授权。

**回归起点**　`scripts/run-all-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Acceptance record

[Foundation matrix, source revisions and reproducible candidate checks](../rwp69-foundation-acceptance.md).
