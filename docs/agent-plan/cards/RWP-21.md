# RWP-21 iOS/iPadOS 会话工具

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　移动 agent。**前置**　[RWP-02](RWP-02.md)、[RWP-18](RWP-18.md)。

**仓库入口**　`ios/QuietDeskMobile/MobileOperationsPanel.swift`、`ios/QuietDeskMobile/MobileCoreSession.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 将聊天、授权摘要、预设、录制和文件导出接入已有操作面板。
2. 用系统文档选择器处理本地保存，随横竖屏和应用生命周期恢复正确状态。

## 专项验收

1. iPhone/iPad 各试会话内旋转、进入后台、磁盘满、拒绝操作；空白处无输入穿透，旧 host 的操作菜单保持可用。

**回归起点**　`scripts/run-mobile-interop-checks.sh`、`scripts/run-android-account-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
