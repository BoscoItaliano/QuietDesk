# RWP-61 网页主控首个闭环

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Web agent。**前置**　[RWP-60](RWP-60.md)。

**仓库入口**　`server/web`、`windows/core/src/viewer.rs`、`ios/QuietDeskMobile/MobileCoreSession.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 从账户页/邀请打开主控，完成会话认证、取首帧、绘制、实时输入与仅看；标签页失焦释放按键。
2. 公开报告浏览器/操作系统支持范围。

首次连接同时提供扫描主机二维码和人工核对指纹入口；显示当前目标、配对与当次授权状态。下次连接复用已验证的主机身份，身份改变提示重新配对。媒体和输入通过 60 建立的 WebRTC 会话传递。

## 专项验收

1. Chromium、Safari、Firefox 按实际解码能力分格。
2. 刷新、断线、输入法、退后台、禁用硬解均有结果，关闭页面回收连接。

**回归起点**　`scripts/run-relay-server-checks.sh`、`scripts/run-account-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
