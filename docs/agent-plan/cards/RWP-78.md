# RWP-78 六轴鼠标、移动游戏键位和输入法

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　外设 agent。**前置**　[RWP-33](RWP-33.md)、[RWP-46](RWP-46.md)。

**仓库入口**　`windows/core/src/input.rs`、`ios/QuietDeskMobile/MobileInputMapper.swift`、`android/app/src/main/java/local/quietdesk/mobile/session`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 分三项做 CAD 六轴输入、按设备保存的触控游戏键位、高回报率鼠标与组合键/IME 路由；沿用系统允许的输入方式。
2. 键位预览、导入与恢复默认独立。

## 专项验收

1. CAD 平移/旋转六轴有反馈；游戏移动/转向、不同键盘布局及中日韩候选词实测；高 RTT 时允许暂停操作，失焦无粘键。

**回归起点**　`scripts/run-input-checks.sh`、`scripts/run-session-termination-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Native entry points and acceptance

- In an authorized iOS or Android viewer session, open **操作 → 游戏触屏键位**. The layout has six physical keys in this order: forward, left, back, right, turn left, turn right. The starting layout is `W A S D LEFT RIGHT`. Preview shows the saved device layout. Import accepts six distinct, space-separated letters, digits, arrow names or `SPACE`. Restore defaults is a separate action. The buttons are disabled by default for each session and can be paused from the same menu. A tap and a hold both send one down and one up, with the hold lasting until the finger is released or the control surface is interrupted.
- The game layout uses regular key input and the active session's input grant. Window focus loss, rotation, permission loss and disconnect discard held touch state. The existing session release path clears remote keys. For physical game acceptance, hold forward and tap turn independently, with both QWERTY and an alternate layout, on iOS and Android against an isolated Mac and Windows game window. Repeat while rotating, losing window focus, revoking control at the host and pausing the layout over a high-RTT link. Verify that no key stays down or resumes after these transitions. Applications that consume only gamepad or physical-device Raw Input require separate acceptance.
- The mobile **输入法** editor keeps pre-edit local. Only committed text can reach the established text/key channels. The **电脑键盘** tab remains the path for remote shortcut combinations while using the mobile keyboard panel. Verify Apple Pinyin, Japanese Kana and Korean on iOS and Gboard or the target OEM's matching IMEs on Android. Include choosing a candidate, cancelling it, deleting during and after composition, and changing focus and permissions before commit. Check ordinary ASCII, a single ASCII candidate, and both negotiated Unicode and legacy ASCII-only receivers in an isolated text window.
- The Windows canvas already collects focused relative-mouse reports from Raw Input and coalesces relative movement through its existing input path. Physical acceptance requires 1,000/4,000/8,000 Hz devices with the cursor locked to an isolated Windows viewer, a receiver recording motion and click order, and tests for loss of focus and changing control permissions. Record device rate, measured delivery rate and input latency.
- A release-supported virtual six-axis device backend and device/CAD acceptance are outstanding. The Windows host's gamepad provider remains disabled by default. The gamepad slots continue to carry gamepad snapshots only. RWP-78 adds no message or capability number. Before offering CAD forwarding, identify the supported signed provider and verify one device's X/Y/Z translation and pitch/yaw/roll individually and simultaneously in the target CAD application, plus unplug, focus loss, revoke and reconnect with all axes neutral.
- To back out the mobile changes, revert the IME commit before the touch-key commit. Saved profiles are local preferences and become inert when the touch-key feature is removed.
