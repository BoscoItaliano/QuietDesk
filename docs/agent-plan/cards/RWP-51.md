# RWP-51 审计导出、通知和管理 API

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-48](RWP-48.md)、[RWP-50](RWP-50.md)。

**仓库入口**　`server/internal/audit`、`server/internal/events`、`server/internal/web`、`account/kernel`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 在已有审计与留存上补组织级查询、分页导出、来访通知和 scoped 管理令牌；事件含 actor、target、action、outcome、时间与关联 ID，按租户过滤。

## 专项验收

1. 权限撤回后下载停止；重复事件不重复计数。
2. 验证 CSV 公式转义、时间区间、限额、令牌到期、设备离线通知及内容脱敏。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
