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
- Source inspection covered macOS canvas scaling and record-backed quality, Windows workspace keyboard and quality settings, and iOS pinch/zoom and device game-key profiles. The Windows screenshot entry and its verification follow below.

## Evidence and rollback

- The macOS synthetic check uses only generated pixel buffers and temporary PNG files. It exercises grant denial and withdrawal, separate sessions, selection of the presented surface ahead of an enqueued frame, absent and stale presentation, reset, and successful and failed file writes. Run `scripts/run-mac-session-tools-checks.sh`.
- The account service tests use isolated SQLite directories and synthetic accounts and devices. `go test ./internal/sessions ./internal/store -run TestSessionNote -count=1` from `server` covers 036 → 037, offline delivery, repeat submission and receipt, cancellation, same-account device isolation, account deletion, and restore invalidation.
- The integration handoff includes the full product build status. Live hardware, a real disk-full volume, save-panel cancellation and native tab switching require manual verification. No production screen, clipboard, message, server or signing material was used.
- For rollback, use a database snapshot taken before 037 if redeploying a server version that cannot open schema 037. Reverting the macOS changes removes these entry points. Removing a local screenshot is a normal file deletion.


## iPhone 和 iPad 截图

iOS/iPadOS 17.4 及以上的普通主控会话可从「连接详情 → 保存远端截图…」选择目标文件夹。Mac 主机须为该会话单独开启截图。仅观看者获得此授权后也可保存，键鼠仍受原有输入权限约束。组织只看策略会阻止主机授予截图。旧端或尚未确认实际呈现帧时，截图入口保持关闭。

选择目录期间撤权、挂断、切换屏幕或退到后台会使本次保存失效。受管会话空闲锁定后，即使收到了解锁消息，仍要等新流实际呈现才能截图。PNG 保留主机已经烧录的水印。隔离 iPad 使用合成 TLS 对端和实际显示层复验了这些条件，也验证了取消和写入失败。真机、真实文件提供方和生产会话仍待验。[模拟器回归](../../../outputs/agent-roadmap/rwp-94/ios/fixture-run.log)


## Windows 主控截图

在会话窗口选「更多操作 → 保存远端截图…」，再在系统对话框选择 PNG 的保存位置。Mac 主机须单独授权截图。Windows 会向主机请求显示器与媒体流的对应关系，只导出经 Direct2D 确认呈现的画面。主机更换显示器、授予新的截图许可或锁定会话时，之前打开的保存操作会失效。键鼠控制仍需自己的授权。

隔离 Wine 覆盖独立授权、原生对话框取消、PNG 像素与水印、旧流、迟到的显示声明和写入错误。实体 Mac 到 Windows 的完整保存流程、真实磁盘满和受管现场再认证仍待验证。[画布与保存](../../../outputs/agent-roadmap/rwp-94/windows/wine-screenshot.log) · [解码入口](../../../outputs/agent-roadmap/rwp-94/windows/wine-ingress.log)


## iPhone 和 iPad 会后留言

登录后进入「账号 → 会后留言」。在普通设备 ID 会话进行期间，被控端可单独批准接收一条留言。连接成功结束后，发送者可向该设备投递，并在收件人打开前撤回。收件人须在对应账号和设备上主动打开。重复提交、无授权的旧端、错误目标及快照恢复均经隔离签名 HTTP 复验。iPhone 和 iPad 模拟器覆盖了打开、投递、撤回与删除。[服务端复验](../../../outputs/agent-roadmap/rwp-94/notes/merged-signed-http.log) · [iPhone](../../../outputs/agent-roadmap/rwp-94/notes/iphone-ui.log) · [iPad](../../../outputs/agent-roadmap/rwp-94/notes/ipad-ui.log)

## Android 会后留言

正常入口为「设置 → 账号 → 会后留言」。普通设备 ID 会话进行时，被控端在共享页批准「允许本次会话结束后接收一条留言」。该会话成功结束后，发件人可写入、重试或撤回。收件人从对应账号和设备手动打开才会看到正文，重新进入页面后需再次点「查看留言」。服务端支持此功能时显示入口。

Android、iOS 和 macOS 的新版请求均携带登录代际。同一账号和设备退出重登后，旧页面排队的写请求会在本机账号桥被拒绝。原有 Go 方法和省略代际的旧桥接调用均保留兼容。复验使用 schema 037。

Android 15 的隔离模拟器用合成的已结束会话和授权验证了打开、投递、双方撤回和切回旧页面。另用真实签名服务和 Android JNI 的设备 ID 握手验证会话资格。在 `53019e9f` 的验证包上另走通了共享页批准、正常挂断、签名投递和手动打开；未批准的会话无法投递。缩短合成记录的剩余期限后，应用清除了到期正文和操作。实体 Android 仍待验。[连续流程](../../../outputs/agent-roadmap/rwp-94/android-notes/live-53019e9f/README.md) · [Android 界面记录](../../../outputs/agent-roadmap/rwp-94/android-notes/android-15-ui.md) · [JNI 回环](../../../outputs/agent-roadmap/rwp-94/android-notes/branch-jni.log) · [服务端复验](../../../outputs/agent-roadmap/rwp-94/android-notes/merged-server.log)


`e804a5c1` 将已确认的批准与撤销结果保留在当前共享服务中。在账号页撤回后，重建共享页或切换画质仍显示「本次会后留言授权已撤销」，点按无效。后续新会话须重新批准。签名服务验证了原会话的发件拒绝和新会话的正常投递。[共享页状态](../../../outputs/agent-roadmap/base-e804a5c1/evidence/android-host/08-revoked-after-quality.json) · [签名复验](../../../outputs/agent-roadmap/base-e804a5c1/evidence/android-host/signed-viewer.log)

## Windows 会后留言

普通设备 ID 会话进行期间，被控人在「共享 → 会话工具」选中参与者后，单独确认允许接收一条会后留言。会话成功结束后，主控在「账号 → 会后留言」选择对应设备记录进行投递；收件人点「打开留言」才会看到正文。打开前可撤回，打开后双方可删除服务器记录。

Windows 实现为 `f61544dc`，复用 schema 037 与现有签名账号桥。页面绑定服务器、账号、设备、登录代际和本地账号助手实例。x64 与 ARM64 通过严格编译。隔离 Wine 使用两个普通账号验证原生对话框的投递、打开前隐藏正文、明确打开和另一条留言的撤回。会话资格由隔离夹具提供。现场批准及实体 Windows 的完整会话仍待验。[Win32 复验](../../../outputs/agent-roadmap/rwp-94/windows-notes/wine-native.log) · [双架构检查](../../../outputs/agent-roadmap/rwp-94/windows-notes/merged-cross-check.log)

### Windows 安装包与现场批准

`c7492b58` 修正了 Windows 资源编译的中文编码。x64 和 ARM64 包内的 8 个对话框、47 处中文文案均已核对，x64 留言窗口已在 Wine 中实际显示。另用两个新安装的普通账号，从设备 ID 入口提交临时码，两次均在现场批准前断开。该环境无法读取 Windows 会话状态（`WTSSessionInfoEx`），独立批准和真实挂断后的发件资格仍需原生 Windows 复验。[各端验证包](../../../outputs/agent-roadmap/rwp-94/notes-release.md) · [窗口与收发](../../../outputs/agent-roadmap/base-c7492b58/evidence/mailbox-ui.log) · [现场批准复验记录](../../../outputs/agent-roadmap/rwp-94/windows-notes/onsite-boundary/README.md)

## Android 保存远端截图

普通会话连接 Mac 后，被控人须为该会话单独批准截图。主控在「更多 → 保存远端截图…」通过系统选择一个文件夹，回到会话后再点「保存当前画面」。此时应用重新检查截图权限、当前显示器与已呈现的视频流，然后从视频 Surface 复制画面。主机烧录的水印随画面保留。选取目录期间没有待写的截图，取消也不会创建文件。

`04078cea` 接入了 MediaCodec 呈现回执、PixelCopy 和 JNI 权限检查，`02d6b9da` 改为在选定目录新建唯一命名的 PNG。失败或写入中撤权时，应用尝试删除本次新建文件。目标提供方离线时，未完成的新文件可能需要用户删除。[JNI 回归](../../../outputs/agent-roadmap/rwp-94/android-screenshot/merged-jni.log) · [Android 构建](../../../outputs/agent-roadmap/rwp-94/android-screenshot/folder-build.log)

Android 15 模拟器通过系统目录选择器和真实 PixelCopy 保存了一张 640×360 合成 PNG。像素核对确认保留主机的组织水印。未授权、撤权和取消均未落盘；测试提供方在创建后拒绝写入时，应用删除了本次创建的文档，两处目标目录的已有文件哈希未变。长时间选址期间曾发生合成会话重连，成功保存用例在同一控制会话内完成。实体设备和全部提供方兼容性仍待验。[模拟器记录与原始证据](../../../outputs/agent-roadmap/rwp-94/android-screenshot/avd-02d6b9da/README.md) · [保存的合成画面](../../../outputs/agent-roadmap/rwp-94/android-screenshot/avd-02d6b9da/saved-frame-b.png)

同一验证包另跑了 Home / 最近任务和写入中撤权。在选择器离开并返回后，点「保存当前画面」才写入恢复后显示的新素材。另一次提供方在写入 32 字节后阻塞，主机正常撤权，解除阻塞后应用删除了同一新文档，已有文件 SHA-256 保持一致。[补充回环与复现夹具](../../../outputs/agent-roadmap/rwp-94/android-screenshot/home-and-revocation/README.md)

安卓截图的回退无需数据迁移。被控端可立刻撤回该会话的截图许可。需要整体回退 Android 入口时，可使用 `77d015c3` 的验证包；源码回退应一起撤销 `02d6b9da` 和 `04078cea`，以免重新引入向选中已有文档写入的中间实现。
