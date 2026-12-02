# RWP-70 服务台、工单与技术员转派

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　服务端 agent。**前置**　[RWP-18](RWP-18.md)、[RWP-27](RWP-27.md)、[RWP-47](RWP-47.md)。

**仓库入口**　`server/internal/sessions`、`server/internal/web`、`server/web`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 建工单、队列、认领、转派、关闭、评价与服务时长。
2. 工单引用协助邀请，转派先通知被协助者，再签发新授权，旧授权即时撤销。

## 专项验收

1. 两人并抢仅一人认领；工单号不能连桌面；旧技术员停止接收画面；工单关闭/重开、SLA 超时和时区报表可核对。

**回归起点**　`scripts/run-account-go-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
