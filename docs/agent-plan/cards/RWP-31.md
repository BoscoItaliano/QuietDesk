# RWP-31 Windows 多会话调度

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Windows agent。**前置**　[RWP-18](RWP-18.md)、[RWP-07](RWP-07.md)。

**仓库入口**　`windows/core/src/host.rs`、`windows/app/src/win/capture.rs`、`windows/app/src/win/canvas.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. Rust 核心维护每会话授权与资源预算。
2. 按屏共享管线，慢观众单独降级；本机能区分、降权或移除参与者。

## 专项验收

1. 一人断线其他人继续；慢端不拖慢全部；旧版主控、切换 Windows 用户、设备热插拔时无上一用户帧和滞留按键。

**回归起点**　`scripts/run-windows-interop-checks.sh`、`scripts/run-windows-wine-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
