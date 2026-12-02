# RWP-82 条件访问、MSP 客户隔离与限时审批

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-48](RWP-48.md)、[RWP-50](RWP-50.md)。

**仓库入口**　`server/internal/accounts`、`server/internal/devices`、`account/kernel`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 建租户委派域、资源组、时间窗口、设备可信度与审批期限。
2. 明确受管资产上直连/配对也执行本机政策；显示决策理由并记录策略版本。

## 专项验收

1. MSP 技术员管理 A 而不能检索 B；离职、审批到期、会话中撤权和离线策略过期均可复验；个人设备保持个人策略。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
