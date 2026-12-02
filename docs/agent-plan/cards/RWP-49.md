# RWP-49 四端团队目录与共享地址簿

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-24](RWP-24.md)、[RWP-48](RWP-48.md)。

**仓库入口**　`Sources/QuietDesk/AccountDeviceSection.swift`、`ios/QuietDeskMobile/MobileAccountViews.swift`、`windows/app/src/win/device_table.rs`、`android/app`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 个人/团队空间明确标记，设备名称显示所有者与权限；受邀者使用短时授权连接，支持取消与多组织切换，缓存按租户隔离。

## 专项验收

1. 团队同名目标不串连，离组/登出后列表和连接授权均失效；只看成员无法从快捷键提升控制权。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
