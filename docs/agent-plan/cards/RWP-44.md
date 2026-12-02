# RWP-44 AV1 分平台编解码

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　媒体 agent。**前置**　[RWP-10](RWP-10.md)、[RWP-03](RWP-03.md)。

**仓库入口**　`Sources/QuietDeskCore/Video.swift`、`windows/app/src/win/codec.rs`、`android/app/src/main/java/local/quietdesk/mobile/session/VideoSurfaceDecoder.java`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 分别探测发送端编码和接收端解码，注册必要的序列头、关键帧和重新协商；采样静态文本与运动素材的同画质码率、能耗。

## 专项验收

1. 支持双方实际输出 AV1；仅解码、一端组件缺失、移动热降频和损坏关键帧均有降档/恢复路径，旧会话继续用原编码。

**回归起点**　`scripts/run-video-checks.sh`、`scripts/run-media-impairment-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
