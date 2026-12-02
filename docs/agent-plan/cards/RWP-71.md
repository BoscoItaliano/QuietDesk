# RWP-71 角色互换、演示与多人指针

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-30](RWP-30.md)、[RWP-31](RWP-31.md)、[RWP-33](RWP-33.md)。

**仓库入口**　`Sources/QuietDesk/Sessions.swift`、`windows/core/src/host.rs`、`ios/QuietDeskMobile/MobileCoreSession.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 按主持人、观看者、操作者分权；将控制权交接与反向共享做成两个明确请求，双方重审新权限。
2. 按参与者绘制指针与字幕，支持移除/退会。

## 专项验收

1. 互换时释放全部修饰键，主控专用设备收到反向邀请只提供指导；并发请求得到唯一输入持有者，被移除者即时停帧。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
