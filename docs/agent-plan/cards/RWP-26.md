# RWP-26 Windows 与 Android 设备列表

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　移动 agent。**前置**　[RWP-23](RWP-23.md)、[RWP-24](RWP-24.md)。

**仓库入口**　`windows/app/src/win/device_table.rs`、`android/app/src/main/java/local/quietdesk/mobile`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 实现与 Apple 相同的组、标签、离线冲突和唤醒状态；确认平台能实际代发时才登记为代理，Android 受后台限制时明确退出候选。

## 专项验收

1. 四端轮流改名与撤销、离线重连、共享网络切换、重复点击唤醒；Windows 选中设备不会因列表刷新变为其他设备。

**回归起点**　`scripts/run-mobile-interop-checks.sh`、`scripts/run-android-account-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
