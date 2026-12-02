# RWP-90 专业画质、环绕声与性能档位

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　媒体 agent。**前置**　[RWP-03](RWP-03.md)、[RWP-11](RWP-11.md)、[RWP-45](RWP-45.md)。

**仓库入口**　`Sources/QuietDeskCore/RemoteAudio.swift`、`windows/app/src/win/codec.rs`、`scripts/analyze-performance.py`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 对 Office 文字、游戏运动、设计渐变三个素材建立实测档。
2. 分别试高分辨率/刷新率、色度与 5.1/7.1 声道映射；记录延迟、带宽、丢帧、功耗和独立光标。

## 专项验收

1. 1080p60、4K60、1440p120 先实测；8K/更高帧率单独记录硬件和画面变化。
2. 每声道识别正确，立体声端回落；营销峰值不当统一门槛。

**回归起点**　`scripts/run-video-checks.sh`、`scripts/run-media-impairment-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
