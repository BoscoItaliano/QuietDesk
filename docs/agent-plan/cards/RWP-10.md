# RWP-10 Rust 主控画质协商

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　协议 agent。**前置**　[RWP-01](RWP-01.md)。

**仓库入口**　`windows/core/src/viewer.rs`、`windows/core/src/video.rs`、`android/rust-jni`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 分别记录解码、呈现、码率和帧率能力。
2. 根据 host、viewer、用户上限取交集；手动修改、弱网降级与重连共用策略。

## 专项验收

1. 给 H.264-only、仅 HEVC 解码、高刷面板各一组金样本。
2. 未知 profile 回落后继续显示，Windows 和 Android 同等输入得到相同协商结果。

**回归起点**　`scripts/run-windows-interop-checks.sh`、`scripts/run-mobile-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
