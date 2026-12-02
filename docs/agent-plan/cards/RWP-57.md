# RWP-57 Linux X11 被控

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Linux agent。**前置**　[RWP-55](RWP-55.md)。

**仓库入口**　`windows/core/src/host.rs`、`windows/core/src/display.rs`、`windows/core/src/video.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 在已登录用户会话接入 X11 采集、输入和权限面板，编码先满足兼容 H.264；显示共享提示、停用入口，切换会话后清除旧授权上下文。

## 专项验收

1. Mac/Win 主控连接 X11，测试分辨率变化、权限退回仅看和注销。
2. 无人登录时只展示经验证可用的能力。

**回归起点**　`windows/core/Cargo.toml`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
