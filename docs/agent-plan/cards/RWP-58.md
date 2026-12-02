# RWP-58 Wayland 被控与恢复边界

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Linux agent。**前置**　[RWP-55](RWP-55.md)。

**仓库入口**　`windows/core/src/host.rs`、`docs/permission-flow.md`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 接入 ScreenCast/RemoteDesktop portal 与 PipeWire，通过桌面选择器取得范围和控制许可。
2. 按 GNOME/KDE 版本测试恢复令牌与服务状态，随时支持用户撤销。

## 专项验收

1. 两桌面环境分别测试拒绝、屏幕热插拔、锁屏、注销、重启。
2. 无持久授权时返回现场同意流程；不采集其他会话。

**回归起点**　`windows/core/Cargo.toml`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
