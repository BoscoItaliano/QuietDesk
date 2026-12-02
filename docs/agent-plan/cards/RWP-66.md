# RWP-66 Swift 严格并发与采集生命周期

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Apple agent。**前置**　[RWP-65](RWP-65.md)。

**仓库入口**　`Package.swift`、`Sources/QuietDesk/Capture.swift`、`Sources/QuietDeskCore/MediaSession.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 先在核心建立并发告警基线，逐模块收拢 actor/队列所有权、取消语义与跨线程回调，再拆分捕获和传输；逐模块收紧编译选项。

## 专项验收

1. 并发建立/销毁连接和屏幕变化，无悬挂任务或回调到旧窗口。
2. 对比性能与 Universal 构建，列举仍需审查的例外。

**回归起点**　`scripts/run-app-checks.sh`、`scripts/run-connection-recovery-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
