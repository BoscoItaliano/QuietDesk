# RWP-47 组织、成员、角色和设备分组

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-04](RWP-04.md)。

**仓库入口**　`server/internal/accounts`、`server/internal/devices`、`server/internal/store`、`server/web`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 引入组织、成员、组、设备归属与角色；现有服务管理员与租户管理员分域。
2. 迁移给个人用户保留原目录，提供邀请、离组、所有权转移和分页。

## 专项验收

1. 两个组织同名设备互不可见。
2. 最后一名所有者离开有明确处理；邀请并发使用唯一，迁移前个人账号和删号流程可复验。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
