# RWP-96 排班预约、并发席位与使用报表

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-48](RWP-48.md)、[RWP-51](RWP-51.md)、[RWP-70](RWP-70.md)。

**仓库入口**　`server/internal/sessions`、`server/internal/audit`、`server/web`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 按团队或教学机房分配可预约设备、时段和并发席位；接入等候、释放、过期和工时查询。
2. 如需收费先接沙箱计量，再单独确定价格与支付方。

## 专项验收

1. 并发预约同一时段只有一人成功，跨时区/夏令时可核对；中断后席位回收，技术员工时、设备占用与账号在线分开。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
