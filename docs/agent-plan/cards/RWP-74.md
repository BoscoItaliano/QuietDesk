# RWP-74 手机现场摄像协助与 AR 标注

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　移动 agent。**前置**　[RWP-33](RWP-33.md)、[RWP-40](RWP-40.md)。

**仓库入口**　`ios/QuietDeskMobile`、`android/app/src/main/java/local/quietdesk/mobile/session`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 现场人员扫码同意后选后摄，支持语音、冻结画面、平面标注；再用受支持的空间跟踪给标记绑定实物，追踪丢失显示需重新定位。

## 专项验收

1. 镜头移动、旋转、暗光与断线分别验；平面标记不能宣传为空间锚点。
2. 系统撤回相机后两端同时显示停止。

**回归起点**　`scripts/run-mobile-interop-checks.sh`、`scripts/run-android-account-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
