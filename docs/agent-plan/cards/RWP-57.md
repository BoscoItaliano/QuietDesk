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

## Ubuntu ARM64 acceptance

- Feature commit `71940fb8` starts from `4302959`. In Ubuntu 24.04.3 ARM64, the installed `quietdesk-client_0.7.3-25_arm64.deb` reported QuietDesk 0.7.3 (25), passed the installed-file and launcher checks, and resolved its AArch64 ELF library dependencies.
- An authenticated, private Xvfb desktop and a temporary PAM/logind session ran the production `quietdesk share` entry as an unprivileged user. With no display or no qualifying login, the host refused to start. The listener opened after the local Start action. An OpenSSL TLS 1.2 PSK client received application messages only after explicit approval. Denial closed the connection, and a direct view-only approval blocked input.
- FFmpeg decoded H.264 Constrained Baseline from the live framebuffer at 1024×768 and again at 800×600 after an XRandR resize. The display update carried a new canvas generation. Both decoded frames had bottom-right RGB (222, 1, 0) from the synthetic red background. With acknowledgments withheld, the legacy TCP stream stopped at three outstanding pictures and resumed after acknowledgment.
- In the approved control session, synthetic pointer and keyboard events reached Xvfb. Downgrade published view-only, released a held key, and blocked later input. Local Stop delivered a termination notice. Logind lock and closing the fixture's PAM session sent the corresponding termination status and released a held key while Xvfb was still running.
- Evidence and fixture scripts are in the task worktree's `outputs/rwp57/`. The fixture used a loopback-only network namespace, overlay-installed packages, and the existing ARM64 guest toolchain. Physical desktops, active seat switching, Mac/Windows viewers, amd64, and Wayland/XWayland hosting remain outside this acceptance. Updated viewers use platform-neutral lock, logout, user-switch and unavailable-desktop messages. Earlier viewers may still label these events as Windows.
- To roll back, close the sharing panel and reinstall the preceding desktop deb. Use `apt install --reinstall ./previous-package.deb` for a package with the same version or `apt install --allow-downgrades ./previous-package.deb` when the preceding version is lower.
