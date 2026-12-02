# RWP-13 macOS 被控连接生命周期拆分

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Apple agent。**前置**　[RWP-02](RWP-02.md)。

**仓库入口**　`Sources/QuietDesk/DeskModel.swift`、`Sources/QuietDesk/Sessions.swift`、`Sources/QuietDesk/CaptureLifecycle.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 把单条入站的凭据、授权、采集、输入和清理封装为独立对象；先用现有单入站策略接回原 UI，再提供按会话关闭接口。

## 专项验收

1. 两次快速启动停止、失败后重试和权限撤回均只释放本次资源；保持现有订阅、多个出站窗口及断开语义。

**回归起点**　`scripts/run-app-checks.sh`、`scripts/run-connection-recovery-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
