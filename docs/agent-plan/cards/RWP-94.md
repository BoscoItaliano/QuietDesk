# RWP-94 截图、会后留言、设备预设与工作台

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-18](RWP-18.md)、[RWP-27](RWP-27.md)。

**仓库入口**　`Sources/QuietDesk/DeskModel.swift`、`windows/app/src/win/workspace.rs`、`ios/QuietDeskMobile/MobileOperationsPanel.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 逐端核对已支持的截图、画面适配、快捷组合、设备级设置。
2. 补显式截图保存、会后留言/离线投递、按设备的画质与键位，以及窗口标签/收藏；留言与临时聊天使用独立授权和留存。

## 专项验收

1. 新设备默认值不变，离线留言可取消且只投目标一次。
2. 截图拒绝或磁盘满有反馈；多窗口切换不串对象，按需清理本地历史。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
