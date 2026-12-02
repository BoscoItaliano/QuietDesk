# RWP-33 标注、反向语音与精细输入契约

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　协议 agent。**前置**　[RWP-18](RWP-18.md)。

**仓库入口**　`Sources/QuietDeskCore/RemoteAudio.swift`、`Sources/QuietDeskCore/Protocol.swift`、`windows/core/src/input.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 分配标注图层/画布版本、方向独立的 Opus 轨道、笔/多点触控事件（坐标、压力、倾斜、抬笔）；设包大小、点数、速率、释放和重置规则。

## 专项验收

1. Swift→Rust 与反向处理越界、乱序、丢失抬笔及重复清屏；麦克风撤销与按住说话松开停止出音，纯观看者不能注入系统输入。

**回归起点**　`scripts/run-windows-interop-checks.sh`、`scripts/run-mobile-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
