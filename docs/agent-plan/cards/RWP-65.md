# RWP-65 分拆 DeskModel 与观察范围

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Apple agent。**前置**　[RWP-02](RWP-02.md)、[RWP-03](RWP-03.md)。

**仓库入口**　`Sources/QuietDesk/DeskModel.swift`、`Sources/QuietDesk/DeskModels.swift`、`Sources/QuietDesk/QuietDeskApp.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 先采集设备表刷新、画质统计与开关设置三条时间线。
2. 沿连接、共享、账户、映射各提取一个状态拥有者，小步迁移观察方式；保留代理订阅与旧数据。

## 专项验收

1. 同一数据负载复测 SwiftUI 更新次数、主线程 p95 和 CPU；实际权限、控制订阅、Caps Lock 恢复及多窗状态各有回归。
2. 未测到卡顿时只报告可证的维护收益。

**回归起点**　`scripts/run-app-checks.sh`、`scripts/run-connection-recovery-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
