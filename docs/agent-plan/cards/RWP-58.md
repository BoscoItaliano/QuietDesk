# RWP-58 Wayland 被控与恢复边界

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Linux agent。**前置**　[RWP-55](RWP-55.md)。

**仓库入口**　`windows/core/src/host.rs`、`docs/permission-flow.md`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 接入 ScreenCast/RemoteDesktop portal 与 PipeWire，通过桌面选择器取得范围和控制许可。
2. 按 GNOME/KDE 版本测试恢复令牌与服务状态，随时支持用户撤销。

## 专项验收

1. 两桌面环境分别测试拒绝、屏幕热插拔、锁屏、注销、重启。
2. 无持久授权时返回现场同意流程；不采集其他会话。

**回归起点**　`windows/core/Cargo.toml`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Ubuntu ARM64 acceptance

The production `quietdesk share` entry uses a fresh portal session after the one-time pairing and local viewer approval. It requests one monitor or window through ScreenCast, or one monitor and keyboard and pointer through a combined RemoteDesktop request. The host only enables input after both devices and the logical stream size are granted. It keeps selection and restore tokens out of persistent storage. Portal closure or replacement, selected source loss, capture size change, logind lock or loss of the active login terminate the connection and require new local approval. A local downgrade releases held input and keeps the picture; a local stop closes both the portal session and PipeWire capture.

- Ubuntu 24.04.3 ARM64 and a loopback-only network ran the generated `quietdesk-client_0.7.3-25_arm64.deb`. The desktop build and three Rust checks passed with at most two compile jobs. Package inspection verified the version, installed files, dynamic dependencies, AArch64 GNU ELF, and SHA-256 checksum. The deb is unsigned.
- A temporary PAM/logind session, Weston 13, an isolated synthetic portal and a real PipeWire producer exercised the packaged entry with the shared TLS protocol. FFmpeg decoded a 320×240 H.264 image with RGB (252, 0, 0). Cancellation and denial closed the pairing before protocol traffic, and view-only and partial device grants blocked input. The combined synthetic grant exercised keyboard and pointer messages, downgrade with key release, lock, logout, portal revocation, source removal and portal owner replacement. The viewer received the terminal state and no new video after termination.
- The packaged X11 entry passed the existing private Xvfb tests for denial, view-only, control, legacy frame acknowledgements, resize, local stop, lock and logout. Existing viewers can still surface Windows-specific text for shared desktop interruption states on Linux.
- GNOME Shell 46.0 with Mutter 46.2 and GNOME portal 46.2 exposed both interfaces. In a temporary headless GNOME session, the production adapter reached the actual ScreenCast and combined RemoteDesktop backends. Each request stayed pending on the desktop consent flow and was closed by its caller. The real desktop prompts were left untouched.
- KDE Plasma 5.27.11's native-app RemoteDesktop backend granted a synthetic-monitor stream without showing the system consent prompt. QuietDesk therefore disables Wayland control when KDE or the KDE portal is detected. The final adapter rejected a forced control attempt before contacting the backend. A separate ScreenCast request reached KDE's real chooser, stayed pending and was then closed by its caller. The probe used a virtual KWin monitor and the distribution's Plasma UI components. [KDE Plasma 5.27 RemoteDesktop implementation](https://github.com/KDE/xdg-desktop-portal-kde/blob/Plasma/5.27/src/remotedesktop.cpp#L89-L155)
- Stock Weston 13 exposed neither ScreenCast nor RemoteDesktop on the isolated session bus. QuietDesk showed that ScreenCast was unavailable. The Weston synthetic-portal run supplies media and lifecycle evidence only.

Real post-consent video and input on GNOME or KDE, Plasma 6 control policy, physical monitor hot-plug, switching users on a physical seat, distribution variants, GPU/DMA-BUF capture, Mac and Windows viewers and amd64 remain unverified. The current flow always requires new consent, including after a portal restart. Existing restore grants and token rotation were outside this acceptance.

Results, fixture source and the deb are in the implementation worktree's `outputs/rwp58/`. For rollback, close the sharing panel and reinstall the preceding desktop deb. See [Linux package and sharing instructions](../../../linux/README.md).
