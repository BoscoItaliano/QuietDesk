# RWP-15 Android 传统配对、组网发布与画质补差

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　移动 agent。**前置**　[RWP-10](RWP-10.md)。

**仓库入口**　`android/app/src/main/java/local/quietdesk/mobile`、`android/rust-jni`、`tailnet`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 分开测试传统留空配对与账号 ID 现场审批，再测“有 Tailnet 地址”和“节点实际监听可达”。
2. 复用信任与撤销、前台采集状态及 MediaCodec 解码探测。

## 专项验收

1. 两台 Android 真机验证首连同意/拒绝/撤销、系统停止投屏、无障碍掉线与回前台；用另一台节点测实际端口。
2. 已实现的路径只补证据。

**回归起点**　`scripts/run-mobile-interop-checks.sh`、`scripts/run-android-account-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
