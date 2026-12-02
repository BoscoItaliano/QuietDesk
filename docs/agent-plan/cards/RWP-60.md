# RWP-60 中继浏览器入口和短期网页设备

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Web agent。**前置**　[RWP-59](RWP-59.md)、[RWP-04](RWP-04.md)。

**仓库入口**　`relay`、`account/kernel`、`server/internal/devices`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 分离网页认证与目标授权，绑定一次性连接票据、目标、Origin 和短期网页设备；中继做有界队列、流控及过载拒绝，保持现有原生端协议。

## 专项验收

1. 标签页刷新、重复票据、错 Origin、用户退出、过载与老中继互通测试；页面从不出现长期主机口令，旧路由继续可用。

**回归起点**　`scripts/run-relay-server-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
