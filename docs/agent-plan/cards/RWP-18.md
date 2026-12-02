# RWP-18 会话权限、聊天、录制告知和预设协议

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　协议 agent。**前置**　[RWP-01](RWP-01.md)。

**仓库入口**　`Sources/QuietDeskCore/Protocol.swift`、`Sources/QuietDeskCore/LiveVideoSettings.swift`、`windows/core/src/messages.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 先交付可动态收紧的权限快照与事件顺序，再分别实现有界聊天、录制请求/受端确认、画质配置、电源结果及系统摘要的可选契约。
2. 每个独立功能单独验证提交。

## 专项验收

1. 撤销与操作同时到达时被控端拒绝；旧端只收旧消息；录制被拒绝时写盘字节为零；聊天重连去重、超长拒绝，预设保留用户自定义。

**回归起点**　`scripts/run-windows-interop-checks.sh`、`scripts/run-mobile-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
