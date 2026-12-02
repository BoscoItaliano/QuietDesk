# RWP-42 远端显示模式匹配与无头可行性

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　媒体 agent。**前置**　[RWP-01](RWP-01.md)、[RWP-03](RWP-03.md)。

**仓库入口**　`Sources/QuietDeskCore/DisplaySelection.swift`、`windows/app/src/win/displays.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 保存原模式和有效期再调整尺寸/刷新率；建立多会话拥有者、热插拔恢复策略。
2. 为无头主机列出公开 API、驱动发行条件和替代显示方式。

## 专项验收

1. 异常退出重启后恢复原显示设置。
2. 物理显示器、无头、HiDPI 均有结果；用户在会话中手动改屏不被清理逻辑覆盖。

**回归起点**　`scripts/run-video-checks.sh`、`scripts/run-media-impairment-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
