# RWP-97 一对多演示、音视频会议与投屏

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-18](RWP-18.md)、[RWP-33](RWP-33.md)、[RWP-71](RWP-71.md)。

**仓库入口**　`Sources/QuietDeskCore/MediaSession.swift`、`ios/QuietDeskMobile/MobileCoreSession.swift`、`windows/core/src/audio.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 从明确发起的只读演示开始，支持主持人选择屏幕、参会者举手及离开；会议语音、摄像头、字幕、共享应用分别授权。
2. 多人规模先评估端到端加密与转发部署。

当前原生演示、会议功能和电视观看覆盖见[实现与隔离验证](../rwp97-presentation.md)。

## 专项验收

1. 一主四观众、慢端、主持人退出时控制权和音视频状态正确；观众默认不能注入输入。
2. TV 端能停止接收，规模、延迟按实测公布。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
