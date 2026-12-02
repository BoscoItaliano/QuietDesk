# RWP-19 macOS 会话工具与本地录制

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Apple agent。**前置**　[RWP-02](RWP-02.md)、[RWP-18](RWP-18.md)。

**仓库入口**　`Sources/QuietDesk/SessionToolsView.swift`、`Sources/QuietDesk/SessionQualityView.swift`、`Sources/QuietDesk/SessionDataChannel.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 接入权限面板、聊天、预设、系统摘要与需确认的电源动作；录制以可封装的样本与时间戳写入用户选择位置，显示两端指示。

## 专项验收

1. Mac 对旧端、Mac 对新端各验。
2. 切屏/改码时分段可播放；磁盘满、拒录、断线、静音均诚实显示，敏感操作不进入聊天记录。

**回归起点**　`scripts/run-app-checks.sh`、`scripts/run-connection-recovery-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
