# RWP-11 Windows HEVC 与高刷新率

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　媒体 agent。**前置**　[RWP-10](RWP-10.md)。

**仓库入口**　`windows/app/src/win/codec.rs`、`windows/app/src/win/codec_hardware.rs`、`windows/app/src/win/gpu_video.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 逐卡探测 MF 编码与解码并试跑一帧，再逐档开放 90/120 Hz 等；处理捕获时钟、队列、渲染、动态码率及 H.264 回退。
2. 首轮分别测 Win→Mac 和 Mac→Win。

## 性能实验顺序

1. 两台物理机先以现有 H.264/60 录基线；用真实滚动网页和运动素材，不用静态桌面的空闲帧率代替显示吞吐。
2. 同一对机器仅换为 HEVC，核对协商 profile、编码和解码组件实际名称；再提高目标帧率。分别计采集、编码、网络、解码与呈现丢帧，避免只看编码回调。
3. 先关闭某一端的 HEVC 能力，再模拟显示器降至 60 Hz；验证降级后色彩、窗口尺寸和输入坐标仍正确。输出每种 GPU/驱动的通过组合。

## 专项验收

1. 1080p60、1440p120 与 4K60 记录实际呈现和 p95 延迟。
2. 移除 HEVC 组件、切远程显示器、设备丢失时回落并取得新关键帧；列出验证过的 GPU。

**回归起点**　`scripts/run-video-checks.sh`、`scripts/run-media-impairment-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
