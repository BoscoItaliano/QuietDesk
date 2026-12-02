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

## ARM64 desktop package acceptance

- The build starts from `7c5cd33`, which contains the desktop launcher and builder in `852047a`. Ubuntu 24.04.3 ARM64 built a release AArch64 GNU ELF using Rust 1.100.0 and Go 1.27.4 with two build jobs. The adapter now links before its SDL2 and FFmpeg dependencies under GNU ld. The ELF names the native glibc loader, SDL 2.30 and FFmpeg 6 libraries. `ldd` found all runtime libraries.
- The `0.7.3-25` desktop deb declares `libegl1` and `libgles2` for SDL's runtime loader calls alongside the generated SDL2 and FFmpeg dependencies. APT resolved the package and `dpkg` installed, verified and purged it in a guest overlay. The installed account bridge reported `loggedOut` in a fresh state directory.
- On Xvfb X11 and nested Weston 13 Wayland with Mesa software EGL, the test ran the installed desktop entry's `quietdesk view` command in a PTY as an unprivileged user. The address flow restored terminal echo after the pairing code and authenticated the synthetic host over loopback TLS 1.2 PSK. Both windows acknowledged H.264 frame 42 and presented a red center pixel (254, 0, 0). Revoking control switched the visible status to View only and preserved the picture. The host then ended the session and the viewer cleared the picture without retrying. The X11 window also closed normally through `WM_DELETE_WINDOW`.
- All three existing ARM64 Linux release tests passed. They cover decoded-frame commit, paired TCP reconnect and cancel, and the legacy Swift LAN greeting against the release binary.
- The ARM64 deb was built from `bb6d942`. The package, SHA-256 checksum and runtime logs are retained in the acceptance worktree's `outputs/rwp56/`. The previous RWP-55 amd64 musl CLI still reports its version under Blink. The amd64 GNU desktop deb and a physical Wayland GPU, real macOS/Windows hosts, account routes, audio devices, clipboard transfers and remote input remain unverified in this pass.
- To roll back the installed package, reinstall the preceding deb with `apt install --allow-downgrades`. The temporary guest installation was purged.
