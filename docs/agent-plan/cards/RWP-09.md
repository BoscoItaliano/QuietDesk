# RWP-09 隐私屏、静音、结束锁屏和本地控制

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Windows agent。**前置**　[RWP-01](RWP-01.md)、[RWP-05](RWP-05.md)。

**仓库入口**　`Sources/QuietDeskCore/SessionEffects.swift`、`windows/app/src/win/displays.rs`、`windows/app/src/win/audio.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 逐项核实现有 Win host 能力，实测通过再通告；内置现场结束方式，记录并恢复原音量、屏幕及输入状态；锁定/解锁遵循系统认证。

## 专项验收

1. 用物理显示器比较本机与主控的画面；拔屏、崩溃、并发退出和权限中途撤回能恢复。
2. 系统不允许的效果在对端标明原因。

**回归起点**　`scripts/run-windows-interop-checks.sh`、`scripts/run-windows-wine-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
