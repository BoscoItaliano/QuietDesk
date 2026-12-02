# RWP-78 六轴鼠标、移动游戏键位和输入法

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　外设 agent。**前置**　[RWP-33](RWP-33.md)、[RWP-46](RWP-46.md)。

**仓库入口**　`windows/core/src/input.rs`、`ios/QuietDeskMobile/MobileInputMapper.swift`、`android/app/src/main/java/local/quietdesk/mobile/session`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 分三项做 CAD 六轴输入、按设备保存的触控游戏键位、高回报率鼠标与组合键/IME 路由；沿用系统允许的输入方式。
2. 键位预览、导入与恢复默认独立。

## 专项验收

1. CAD 平移/旋转六轴有反馈；游戏移动/转向、不同键盘布局及中日韩候选词实测；高 RTT 时允许暂停操作，失焦无粘键。

**回归起点**　`scripts/run-input-checks.sh`、`scripts/run-session-termination-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
