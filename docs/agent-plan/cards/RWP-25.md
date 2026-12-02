# RWP-25 Apple 设备列表、同步与唤醒

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Apple agent。**前置**　[RWP-23](RWP-23.md)、[RWP-24](RWP-24.md)。

**仓库入口**　`Sources/QuietDesk/AccountDeviceSection.swift`、`ios/QuietDeskMobile/MobileConnectionViews.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 在 Mac/iOS 上把本机连接记录与账号条目按稳定身份关联；显示标签、冲突、代理选择及真实唤醒阶段，支持取消等待。

## 专项验收

1. 同名异机不错误合并；退出账号后另一账号看不到备注；无已登记代理提示可行操作，代发后目标未现身仍显示等待。

**回归起点**　`scripts/run-app-checks.sh`、`scripts/run-connection-recovery-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
