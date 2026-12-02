# RWP-84 设备资产、健康监测与告警

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-47](RWP-47.md)、[RWP-51](RWP-51.md)。

**仓库入口**　`server/internal/devices`、`server/internal/events`、`server/internal/retention`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 从已有版本/系统信息扩充获准的 CPU、磁盘、硬件和软件清单；增量上报、最后采集时间、采集失败、阈值和恢复事件。
2. 纳入上下线订阅、静默期和告警去重。

## 专项验收

1. 磁盘压力与恢复各触发一条通知。
2. 离线不报健康，告警风暴限流；卸管后删除数据，跨租户导出被拒。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
