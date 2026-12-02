# RWP-20 Windows 会话工具与本地录制

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Windows agent。**前置**　[RWP-12](RWP-12.md)、[RWP-18](RWP-18.md)。

**仓库入口**　`windows/app/src/win/canvas.rs`、`windows/app/src/win/pipeline.rs`、`windows/app/src/win/audio.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 原生工具栏接入授权、聊天、摘要和预设。
2. 按会话分配录制器；封装阶段检测音轨/格式，必要时分段或显式转码，磁盘故障不拖死会话。

## 专项验收

1. Windows 主控与 Mac 主控互换角色，检查音画同步、拒录、改分辨率、中断后的可播放文件；仅看凭据不能触发电源动作。

**回归起点**　`scripts/run-windows-interop-checks.sh`、`scripts/run-windows-wine-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
