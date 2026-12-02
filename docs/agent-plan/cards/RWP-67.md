# RWP-67 macOS、iOS 国际化与无障碍

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Apple agent。**前置**　[RWP-02](RWP-02.md)。

**仓库入口**　`Sources/QuietDesk/QuietDeskApp.swift`、`ios/QuietDeskMobile/MobileOperationsPanel.swift`、`Resources`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 将稳定 UI 文案和错误原因移入资源；提供中文/英文复数、日期、尺寸和系统偏好；VoiceOver 顺序、键盘导航和动态字体与状态绑定。

## 专项验收

1. 长设备名、英文窄窗、超大字体以及屏幕阅读器操作覆盖同意、拒绝和断开。
2. 协议/日志字段不随显示语言变化。

**回归起点**　`scripts/run-app-checks.sh`、`scripts/run-connection-recovery-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
