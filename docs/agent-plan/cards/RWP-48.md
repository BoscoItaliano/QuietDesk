# RWP-48 按主体、资源与动作授权

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-47](RWP-47.md)。

**仓库入口**　`account/wire`、`account/kernel`、`server/internal/sessions`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 为团队资源发短时受众绑定的授权，主机逐次验证主体、目标、动作、到期及撤销版本；本地拒绝优先。
2. 在线撤销终止相关在途会话。

## 专项验收

1. 重放、错目标/受众、时钟偏差、离组重连和断网过期分别测试。
2. 记录在线撤销延迟与离线风险窗口。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
