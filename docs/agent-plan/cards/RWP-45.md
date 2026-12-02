# RWP-45 10-bit HDR 与跨平台色彩

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　媒体 agent。**前置**　[RWP-10](RWP-10.md)、[RWP-03](RWP-03.md)。

**仓库入口**　`Sources/QuietDesk/Capture.swift`、`Sources/QuietDeskCore/VideoDecoder.swift`、`windows/app/src/win/gpu_video.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 先做有能力的 Mac→Mac/iPad，再扩 Win 的 Main10、4:4:4 和渲染组合。
2. 传递色域、传递函数、范围和位深，接收端无法呈现时色调映射 SDR。

## 专项验收

1. 用灰阶、色卡和文字图在 HDR/SDR 各录实际呈现与回退元数据。
2. 黑白位、肤色和过曝可辨，SDK 可创建不等于实屏验证。

**回归起点**　`scripts/run-video-checks.sh`、`scripts/run-media-impairment-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
