# RWP-72 限定应用/窗口的远程协助

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-18](RWP-18.md)、[RWP-28](RWP-28.md)。

**仓库入口**　`Sources/QuietDesk/Capture.swift`、`windows/app/src/win/capture.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 系统选择器绑定指定窗口；验证子窗口、弹窗、遮挡、最小化、跨屏及焦点切换。
2. 先交付窗口观看，能证明输入限制在目标窗口后再开放控制；支持已批准应用快捷启动。

## 专项验收

1. 将聊天软件覆盖一半桌面，主控只见允许内容；关闭窗口即停止，绝不自动扩为全桌面，点击其他应用被拒。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## macOS approved application shortcut

On macOS 15.2 and later, the guest can register, replace or remove one app from the temporary-assistance panel. The entry belongs to the current guest process and expires on exit. Registration accepts a validly signed local macOS application bundle intended to show ordinary windows. It keeps the canonical location, bundle identifier and code directory hash in memory. The launch uses the registered bundle through Launch Services. A changed, moved or invalid bundle requires a fresh registration.

After confirming the technician's identity, the guest can open the registered app and select one of its windows in the system picker. The selected window must belong to the process that Launch Services returned. Cancellation, a mismatched owner, app exit or loss of the window ends the assistance flow. Sharing retains the existing view-only scope and lease. The manual window and full-screen choices remain available. On macOS 14.2–15.1, use manual window selection because the system filter does not expose the included window on those versions. Technicians with existing temporary-assistance permission negotiation can view the shortcut session without an update. Clients missing that negotiation cannot receive video.

Run `scripts/run-mac-assist-checks.sh` for the isolated signed app, app identity checks and synthetic assistance sessions. Native acceptance still needs the macOS system picker with a dedicated test window, including selecting another app, cancelling selection, closing the selected window, quitting the app, and repeating under both brand profiles. Verify the manual window path on macOS 14.2–15.1 and the shortcut on macOS 15.2 or later.
