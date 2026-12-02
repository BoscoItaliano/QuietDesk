# RWP-83 Webhook、SIEM 与工单连接器

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-51](RWP-51.md)、[RWP-70](RWP-70.md)。

**仓库入口**　`server/internal/events`、`server/internal/audit`、`server/internal/outbound`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 提供签名 webhook、事件游标、幂等键、退避、重放和死信队列；做一个 ServiceNow 或同类测试连接器。
2. 按租户限定目标并使用现有出站校验。

## 专项验收

1. 重复/乱序事件不会重复建单；签名失败、密钥轮换、接收端 429/宕机后可补投。
2. 导出到 SIEM 的事件可与授权日志对账。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
