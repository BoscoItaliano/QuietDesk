# RWP-93 企业私有部署、高可用与运营容量

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-48](RWP-48.md)、[RWP-53](RWP-53.md)。

**仓库入口**　`server/deploy`、`relay`、`server/internal/store`、`server/e2e`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 对轻量单节点保留现有部署与备份。
2. 先测瓶颈，再设计高可用拓扑、会话归属、故障转移与密钥恢复；云桌面租用、席位、用量及计费对接列独立选型试点。

## 专项验收

1. 在隔离部署做备份恢复、失一节点、扩容、回滚和租户配额。
2. 记录恢复时间和数据损失窗口；不能证明多写一致性时只发布单写拓扑。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Implementation evidence

See the [private deployment and cold standby runbook](../../../server/deploy/enterprise/recovery.md) for the single-writer topology, manual fencing, credential and queue reconciliation, rollback, and repeatable capacity checks. The recovery drill uses real server processes and synthetic data on one host. Headscale expansion and migration rollback use loopback API doubles. These tests establish manually operated snapshot recovery. Physical host fencing, network partition, full client recovery, and WAN availability remain field acceptance gates.
