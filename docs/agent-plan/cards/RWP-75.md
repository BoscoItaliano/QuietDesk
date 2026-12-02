# RWP-75 本地麦克风和摄像头映射到远端应用

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　外设 agent。**前置**　[RWP-33](RWP-33.md)、[RWP-16](RWP-16.md)。

**仓库入口**　`Sources/QuietDeskCore/RemoteAudio.swift`、`windows/app/src/win/audio.rs`、`windows/installer`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 两个子功能各自提交。
2. 主控选择实物设备，被控端通过可发行的系统虚拟设备呈现；先交付 Windows 受端，再评 macOS。
3. 会话与设备独占租约、同意、用量指示独立。

## 专项验收

1. 在远端会议软件的设备列表选中 QuietDesk 麦克风/摄像头并使用。
2. 两路分别撤回、热拔、崩溃、重连串流均无残留；记录应用与设备型号。

**回归起点**　`scripts/run-input-checks.sh`、`scripts/run-session-termination-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
