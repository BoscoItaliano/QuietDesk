# RWP-72 限定应用/窗口的远程协助

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-18](RWP-18.md)、[RWP-28](RWP-28.md)。

**仓库入口**　`Sources/QuietDesk/Capture.swift`、`windows/app/src/win/capture.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 系统选择器绑定指定窗口；验证子窗口、弹窗、遮挡、最小化、跨屏及焦点切换。
2. 先交付窗口观看，能证明输入限制在目标窗口后再开放控制；支持已批准应用快捷启动。

## 专项验收

1. 将聊天软件覆盖一半桌面，主控只见允许内容；关闭窗口即停止，绝不自动扩为全桌面，点击其他应用被拒。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
