# RWP-95 手机被协助与商用受管设备能力

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　移动 agent。**前置**　[RWP-28](RWP-28.md)、[RWP-48](RWP-48.md)、[RWP-63](RWP-63.md)。

**仓库入口**　`android/app/src/main/AndroidManifest.xml`、`ios/Info.plist`、`server/internal/devices`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 逐厂商评估受管 Android、专用设备与正式 OEM SDK；另外评估 iOS 系统提供的当次协助/指点、电视投屏与可采购配件。
2. 区分公开应用、OEM 授权与带外硬件。

## 专项验收

1. 按型号列远端观看/输入/解锁能否实测，撤销管理或停止广播立即失效。
2. 缺协议、签约或样机即交可采购条件与测试单。

**回归起点**　`scripts/run-mobile-interop-checks.sh`、`scripts/run-android-account-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
