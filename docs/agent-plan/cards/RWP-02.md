# RWP-02 Swift 应用会话扩展入口

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Apple agent。**前置**　[RWP-01](RWP-01.md)。

**仓库入口**　`Sources/QuietDesk/SessionDataChannel.swift`、`ios/QuietDeskMobile/MobileCoreSession.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 把新消息按会话路由到小型处理器，声明所需能力、实际授权和会话生命周期；旧入口逐步适配。

## 专项验收

1. 并发两个窗口与 iPad 旋转后处理器仍归属原会话。
2. 取消/断线释放回调，旧剪贴板和 Caps Lock 检查通过。

**回归起点**　`scripts/run-app-checks.sh`、`scripts/run-connection-recovery-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
