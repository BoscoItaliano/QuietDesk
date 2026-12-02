# RWP-56 Linux 原生主控

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Linux agent。**前置**　[RWP-55](RWP-55.md)。

**仓库入口**　`windows/core/src/viewer.rs`、`windows/core/src/audio.rs`、`windows/core/src/input.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 接入 Linux 原生窗口、硬解/软解、系统音频和键鼠；从地址、邀请和账号入口接入，完成缩放、剪贴板审批与断线重连。

## 专项验收

1. Linux→Mac/Win，X11/Wayland 各测快捷键、混合缩放、音频设备切换、旧 host 与仅 TCP；检查取消后资源释放。

**回归起点**　`windows/core/Cargo.toml`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。
