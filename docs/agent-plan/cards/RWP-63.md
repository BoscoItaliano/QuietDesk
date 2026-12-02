# RWP-63 iPhone/iPad 发起仅观看共享

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　移动 agent。**前置**　[RWP-01](RWP-01.md)、[RWP-03](RWP-03.md)。

**仓库入口**　`ios/QuietDeskMobile.xcodeproj`、`ios/Info.plist`、`ios/QuietDeskMobile/MobileCoreSession.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. iOS 17 基线验证系统启动的 ReplayKit 广播，按新 SDK 可用性另评 ScreenCaptureKit；短期绑定本次主控。
2. 先试签名、扩展内存和 IPC，再做接收端和系统停止回调。

## 专项验收

1. 两台真机启停、来电、锁屏、杀主应用、撤回授权；停止后不再有帧或音轨。
2. 个人重签与正式分发分别验证。
3. 公开第三方能力为观看和指导。

**回归起点**　`scripts/run-mobile-interop-checks.sh`、`scripts/run-android-account-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
