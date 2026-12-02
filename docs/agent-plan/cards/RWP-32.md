# RWP-32 同一主机多屏同时分窗

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-30](RWP-30.md)、[RWP-31](RWP-31.md)。

**仓库入口**　`Sources/QuietDeskCore/DisplaySelection.swift`、`windows/app/src/win/displays.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 给每个附加视频流绑定稳定显示器身份、窗口、坐标、比例及会话组。
2. 缩略图、拼接、分窗和切换复用同一目录；预算不足时降画质。

## 专项验收

1. 双屏混合 DPI、负坐标、旋转、只拔副屏、只关一窗全部不会点错屏。
2. 截图能证明多个屏同时显示，也记录总码率。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
