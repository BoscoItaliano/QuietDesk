# RWP-40 看远端摄像头与 PDF 打印

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-18](RWP-18.md)、[RWP-33](RWP-33.md)。

**仓库入口**　`Sources/QuietDeskCore/FileTransferClient.swift`、`windows/core/src/file_transfer.rs`、`Sources/QuietDesk/SessionToolsView.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 分别开发两条流程。
2. 被控端现场选择摄像头并确认，指示持续至结束；PDF 由被控端显式选取，经文件通道传给主控，再由主控调用系统打印面板。

## 专项验收

1. 相机忙/撤权即时停止，切镜头无旧画面泄漏。
2. 拒收、恶意文件名、并行打印、取消均可处理；打印机接单与传输完成分别展示。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
