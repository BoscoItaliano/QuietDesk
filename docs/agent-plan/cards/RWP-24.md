# RWP-24 个人地址簿同步与冲突

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-04](RWP-04.md)。

**仓库入口**　`server/internal/store`、`server/internal/devices`、`account/kernel/storage.go`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 增加别名、稳定设备引用、分组、标签、置顶和墓碑；按账号做增量同步、游标和版本冲突，离线修改提供覆盖/合并选择，字段白名单排除凭据。

## 专项验收

1. 两台设备同时改名/删组、离线设备恢复、全量重建、同名跨账号各测一次。
2. 旧用户空集合能使用原设备目录。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
