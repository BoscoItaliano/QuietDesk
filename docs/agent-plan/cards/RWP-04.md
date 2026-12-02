# RWP-04 用户设备与受管主机身份关联

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md) · [Managed machine API](../managed-machines.md)

**主责**　服务端 agent。**前置**　可以首批领取。

**仓库入口**　`server/internal/devices`、`account/kernel`、`server/internal/store`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 为机器登记独立身份，所有者确认后与已有设备关联；记录主体、撤销版本和最近在线角色，目录能合并展示。
2. 迁移允许旧记录缺关联。

## 专项验收

1. 同名异机保持两项。
2. 重装、换用户、双重绑定、重复解绑、被盗旧凭据重连都有可预期结果，个人设备仍能连接。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
