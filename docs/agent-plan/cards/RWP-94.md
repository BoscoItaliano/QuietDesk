# RWP-94 截图、会后留言、设备预设与工作台

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　桌面 agent。**前置**　[RWP-18](RWP-18.md)、[RWP-27](RWP-27.md)。

**仓库入口**　`Sources/QuietDesk/DeskModel.swift`、`windows/app/src/win/workspace.rs`、`ios/QuietDeskMobile/MobileOperationsPanel.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 逐端核对已支持的截图、画面适配、快捷组合、设备级设置。
2. 补显式截图保存、会后留言/离线投递、按设备的画质与键位，以及窗口标签/收藏；留言与临时聊天使用独立授权和留存。

## 专项验收

1. 新设备默认值不变，离线留言可取消且只投目标一次。
2. 截图拒绝或磁盘满有反馈；多窗口切换不串对象，按需清理本地历史。

**回归起点**　`scripts/run-session-tools-checks.sh`、`scripts/run-windows-interop-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## macOS and account-service implementation

- In the host's active sharing session, explicitly enable screenshot saving for that viewer. The viewer uses **Save Remote Screenshot** in the Remote Control menu or the existing Control–Command–S shortcut. The app checks the active window and its AVFoundation presented surface before opening the PNG save sheet. An organization view-only policy blocks the grant, and a required watermark is already part of the encoded host frame. macOS 14.4 is required for screenshot capture. The app remains compatible with macOS 14.0.
- In a verified device-ID session, the host can allow one after-session note. The sender opens **Account → After-session notes** after a successful session. The server holds the note for the exact recipient installation and permits cancellation until the recipient explicitly opens it. Both parties can remove the server copy after delivery. The database expires grants and notes after seven days. Restore clears note bodies and closes restored grants. Temporary invites, organization sessions, and legacy pairing do not use this mailbox.
- The existing per-device video quality selection remains the starting preference for a saved record. Keyboard settings now offer a device override for forwarding system shortcuts in windowed mode. Select the global setting to clear the override. Remove a device record to clear its saved preferences and favorite. Session windows can be grouped as native tabs from **Remote Control** while a session window has focus. Use the sidebar star to filter saved records.
- Source inspection covered macOS canvas scaling and record-backed quality, Windows workspace keyboard and quality settings, and iOS pinch/zoom and device game-key profiles. Windows and iOS have no new RWP-94 product entry points in this implementation.

## Evidence and rollback

- The macOS synthetic check uses only generated pixel buffers and temporary PNG files. It exercises grant denial and withdrawal, separate sessions, selection of the presented surface ahead of an enqueued frame, absent and stale presentation, reset, and successful and failed file writes. Run `scripts/run-mac-session-tools-checks.sh`.
- The account service tests use isolated SQLite directories and synthetic accounts and devices. `go test ./internal/sessions ./internal/store -run TestSessionNote -count=1` from `server` covers 036 → 037, offline delivery, repeat submission and receipt, cancellation, same-account device isolation, account deletion, and restore invalidation.
- The integration handoff includes the full product build status. Live hardware, a real disk-full volume, save-panel cancellation and native tab switching require manual verification. No production screen, clipboard, message, server or signing material was used.
- For rollback, use a database snapshot taken before 037 if redeploying a server version that cannot open schema 037. Reverting the macOS changes removes these entry points. Removing a local screenshot is a normal file deletion.
