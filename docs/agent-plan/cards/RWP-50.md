# RWP-50 版本化策略、权限配置档与水印

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-18](RWP-18.md)、[RWP-48](RWP-48.md)。

**仓库入口**　`server/internal/devices`、`account/kernel`、`Sources/QuietDeskCore/SessionEffects.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 按组织→组→设备合并限制并展示有效来源；主机执行，支持版本回滚和离线缓存。
2. 水印分别验证观看、截图及录制合成层，注明能覆盖的路径。

## 专项验收

1. 两条互斥规则取更严格结果；策略收紧立即生效，旧主控也受约束；离线过期有状态，水印可访问且不遮挡结束键。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
