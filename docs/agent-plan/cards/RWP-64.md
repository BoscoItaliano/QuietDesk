# RWP-64 新平台互通与可用性表

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　质量 agent。**前置**　[RWP-56](RWP-56.md)、[RWP-57](RWP-57.md)、[RWP-58](RWP-58.md)、[RWP-62](RWP-62.md)、[RWP-63](RWP-63.md)。

**仓库入口**　`scripts/run-mobile-interop-checks.sh`、`docs/mobile.md`、`docs/security.md`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 连接同一套新旧主机，对桌面 Linux、三种浏览器和 iOS 共享作端到端矩阵；逐格写现场同意、认证、权限、资源限制和测试版本。

## 专项验收

1. 每条标作支持的路径能连接、取消和断开；因桌面门户、证书或硬件未验的组合保留限制，附恢复操作。

**回归起点**　`scripts/run-all-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Isolated acceptance matrix

Source baseline `2f581528` includes the RWP-56 package fixes, the RWP-57 X11 host, the RWP-58 portal result `900399cc`, RWP-62 browser collaboration and the RWP-63 broadcast implementation `f4fe7fa0`. Testing reused QuietDesk 0.7.3 build 25 packages and pinned fixtures from the upstream cards. The Go account integration test used the baseline server and browser test driver with the reused RWP-62 controller and host helper. macOS 26.5.2 arm64 supplied the browser and codec runtime. Ubuntu 24.04.3 arm64 ran the packages in a disposable overlay with loopback networking and temporary users or login sessions.

| Route and ordinary entry | Authentication and local consent | Result and resource boundary |
| --- | --- | --- |
| Linux X11 viewer → Mac/Windows-compatible test host. Installed launcher, **Address** | One-time code via the native PTY prompt and TLS 1.2 PSK. The test host supplies the initial grant and the subsequent revocation. | Packaged native SDL in Xvfb, FFmpeg software H.264. Frame 42 acknowledged, red frame presented, control revocation kept viewing, host termination cleared the frame without retry, and normal window close exited. The remote endpoint is an OpenSSL fixture that replays the shared legacy greeting from RWP-01. The Swift and Rust greetings have equivalent fields. Mac and Windows product hosts, clipboard, real audio and hardware decode are pending. |
| Linux Wayland viewer → Mac/Windows-compatible test host. Same launcher | Same direct pairing and synthetic host consent. | Packaged native SDL in nested Weston with software EGL. First frame, revoke and host end are covered. Wayland viewer window-close automation, GPU, real audio and the native remote hosts remain pending. Account/invitation and WAN routing are separate gates for both Linux viewer rows. |
| Mac/Windows viewer → Linux X11 host. Linux **Share this desktop** / `quietdesk share` | One-time TLS PSK and actual QuietDesk host panel. No app traffic before the host chooses. Denial closes the connection. | Native installed Linux capture and input on Xvfb, with an OpenSSL wire viewer. View-only blocks input. Control downgrade releases held input. Resize, local Stop, lock and logout exercised. The legacy TCP window stops at three unacknowledged pictures. Native Mac/Windows viewer UI, physical users/monitors and hardware are pending. Older viewers may still display Windows wording on shared interruption states. |
| Desktop viewer → Linux Wayland host with synthetic portal. Same Share entry | One-time TLS PSK, local panel and disposable portal grant. One source per session. Both keyboard and pointer grants plus logical size required for control. | Packaged Linux host and real PipeWire transport, synthetic portal and wire viewer. Fresh replay covered cancellation, denial, partial grant, view-only, control, lock, logout, revoke, source loss and portal replacement. The verifier checked for a terminal state followed by no additional frames. |
| Desktop viewer → GNOME 46.0/Mutter 46.2 and GNOME portal 46.2 | Actual ScreenCast and RemoteDesktop requests reached the system consent flow. Caller canceled the pending requests. | Selector boundary only. Successful capture/input after granting, seat transitions and physical hot-plug are pending. |
| Desktop viewer → KDE Plasma/portal 5.27.11 or stock Weston 13 | KDE actual ScreenCast chooser stayed pending until canceled. RWP-58 blocked KDE control locally after detecting a backend that could grant it silently. Stock Weston lacked both portal interfaces. | KDE chooser boundary only with view-only advertised. Plasma 6, actual granted video and other compositor versions remain pending. Use X11 for attended control where available. |
| Chrome 158.0.8127.91 → RWP-62 Mac host. Mac **Local Sharing → Browser Access**, temporary account browser page or manual fingerprint invitation | Login-scoped, one-use ticket on the account path. Browser pins the host fingerprint and authenticates the invitation and ephemeral DTLS identity. Host approves viewing and grants input separately. | Browser controller and native Swift/Go host session with generated VideoToolbox H.264 frames and an input recording sink. First frame, canceling the control request, granted input, revoke, host stop, refresh and account logout covered across runs. Browser collaboration exercised file cancel/retry, clipboard manual fallback, synthetic display selection, silence over Opus and fullscreen. The tested transfer is streamed in 12 KiB chunks. Product caps are one active file up to 1 GiB and a five-minute session. |
| Playwright WebKit 27.2 → RWP-62 Mac host. Same entry | Same authenticated pairing and consent. | Account and invitation loops passed, including decoded video, input release and logout. Manual text fallback with the clipboard API hidden, streaming fixture save, revoke and generated audio exercised. Actual Safari, native save dialogs and actual mobile rotation/background remain pending. |
| Playwright Firefox 151.0 → Mac browser controller | The engine capability check ran before sending an offer. | This build exposed no WebRTC H.264, so the test verified the early stop. Pairing, media and permissions remain unverified for Firefox builds with H.264. Use an engine with a verified H.264 path or a native viewer. |
| Chrome → RWP-61 Mac host helper, and RWP-61 Chrome controller → RWP-62 host | Same one-use invitation, fingerprint and host viewing approval. | H.264 over relay decoded both ways. The older helper is the pinned RWP-61 fixture. Treat collaboration as capability-dependent. Windows and Linux browser host roles and earlier hosts without browser pairing were outside this run. |
| iOS host → desktop viewer. **Account → Temporary Assistance → Share this device's screen** | Short-lived guest invitation, explicit local view-only approval, the system broadcast start confirmation and a system-trusted HTTPS account server. | RWP-63 macOS harness passed one-time mailbox consumption, expired/replayed/stopped grants, re-arming, old desktop protocol negotiation, rotated frames and actual H.264 encode/decode. RWP-63 retained a prior isolated simulator launch with the extension bundled. ReplayKit broadcast callbacks and the Mac/Windows desktop UI remain pending. The sharing profile is video-only, up to a 1280-pixel long edge at 10 fps and 2 Mbps. |

### Stop and recover

- On Linux choose **Stop sharing** or close the panel. On Wayland cancel selection in the system chooser or stop sharing through the desktop indicator. Lock, logout, portal restart or loss of the selected source requires a fresh invitation and fresh local approval. If ScreenCast is unavailable, check the portal backend and PipeWire in the active desktop session. For package rollback, stop the share and reinstall the preceding compatible deb. See the [Linux user guide](../../../linux/README.md).
- In the browser use **Disconnect** or end the session on the Mac. The Mac can revoke control independently of viewing. Reissue the invitation after cancellation, reload, logout or expiry. If the host fingerprint changed, verify it on the Mac before saving it again. Missing clipboard access can use the manual text field. Save requires browser support for the streaming picker. See the [browser user guide](../browser-host-pairing.md).
- On iPhone or iPad use QuietDesk's stop control or stop the broadcast from the system indicator or Control Center. Restart with a fresh invitation and consent. For an unavailable sharing entry check the embedded extension and a matching, authorized App Group on both targets. A server with custom certificate pinning requires a supported trust configuration before sharing. See [RWP-63](RWP-63.md) and the [mobile guide](../../mobile.md).

### Evidence and open gates

The RWP-64 task's `outputs/rwp64/` contains the latest loopback logs and a manifest of inputs. The [RWP-56](RWP-56.md), [RWP-57](RWP-57.md), [RWP-58](RWP-58.md), [RWP-62](RWP-62.md) and [RWP-63](RWP-63.md) evidence remains tied to each upstream artifact. Package integrity checks reuse earlier release artifacts. The RWP-62 macOS Universal signature and minimum deployment version come from that artifact’s original verification.

Release acceptance still needs native Mac and Windows counterparts to Linux, GNOME/KDE post-consent media and input where supported, actual Safari, and two signed iOS devices exercising start, stop, calls, lock, main app termination, revocation, and extension peak memory. Confirm the last video timestamp and absence of further frames after termination, including on personal re-signing and official distribution. Physical audio devices, monitors, real capture and control permissions, and mainland-to-overseas or other public networks were outside the isolated run.
