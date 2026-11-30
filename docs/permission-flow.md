# 权限生效与引导流程

权限界面显示当前进程和系统服务的实际状态。「系统设置已勾选」「当前具有该权限」「现有会话已恢复输入」是三个需要分别核对的状态。桌面会话只在宿主授权与本地控制条件同时满足时接收输入。

## macOS

| 权限 | 用途 | 实际检测 |
| --- | --- | --- |
| 屏幕录制 | 共享端从 ScreenCaptureKit 获取所选屏幕。授权生效后，回共享页由用户点击「开启共享」。 | `CGPreflightScreenCaptureAccess()`，启动采集失败时显示实际错误。 |
| 辅助功能 | 被控 Mac 注入键鼠。控制 Mac 的本地 Caps Lock/系统快捷键监听也需要它。只观看的共享可在辅助功能缺失时继续。 | `AXIsProcessTrusted()`，宿主并同时核对「允许远端控制」开关。 |
| 输入监控 | 控制 Mac 监听 Caps Lock 和符合焦点条件的快捷键。 | `IOHIDCheckAccess(kIOHIDRequestTypeListenEvent)`，监听器还要成功启动并保持运行。 |

1. QuietDesk 从对应入口打开系统设置，与可浮在设置旁的独立引导面板。把面板的 QuietDesk 应用图标拖入对应列表，或在 Finder 中定位当前应用。面板显示正在使用的应用路径。在已勾选但仍未生效时，完全退出并重新打开正确的 App，再使用「重新检测」，无需反复添加同一项目或重复触发系统请求。
2. 引导可见、会话连接或 Caps Lock 功能启用时，模型约每两秒检查需要的权限，也可在回到应用或主动重新检测时刷新。引导在对应实际权限生效后自动关闭。各入口共用面板，不重复弹同类引导。权限生效本身不会替用户点击共享或抢回画布键盘焦点。
3. 已连接宿主的辅助功能状态或本机控制开关改变时，重新计算有效控制权、释放远端按键，并向订阅实时控制状态的客户端发送更新。旧端若不能订阅，按界面提示重新连接。恢复后仍按当前画布焦点、暂停和控制规则发送输入。
4. 本地 Caps Lock 需要权限与监听都就绪。系统因超时禁用事件 tap 时先清除未完成手势并尝试恢复。权限失效或恢复失败显示状态，支持重新检测。时序见 [Caps Lock 与输入焦点](caps-lock-confirmation.md)。

实现见 [PermissionGuide.swift](../Sources/QuietDesk/PermissionGuide.swift)、[PermissionNextStepView.swift](../Sources/QuietDesk/PermissionNextStepView.swift)、[DeskModel.swift](../Sources/QuietDesk/DeskModel.swift) 和 [CapsLockMonitor.swift](../Sources/QuietDesk/CapsLockMonitor.swift)。

### loginwindow 自动化

远端正常重启、关机是独立的宿主系统动作。被控 Mac 在会话允许操作且系统未锁定时，检查向 `loginwindow` 发送相应 Apple Event 的 Automation 权限。若尚需同意，宿主本机显示系统提示，同时远端收到说明。现场用户允许 QuietDesk 控制 `loginwindow` 后再发同一操作。若已拒绝，在被控 Mac 的「系统设置 → 隐私与安全性 → 自动化」开启对应项，并重试。锁屏动作走独立机制。移动界面对重启和关机另有操作确认。

[build-app.sh](../build-app.sh) 写入 `NSAppleEventsUsageDescription`。[sign.sh](../scripts/sign.sh) 在 Developer ID hardened runtime 分支给 App 添加 `com.apple.security.automation.apple-events`。[RemoteDesktopActions.swift](../Sources/QuietDesk/RemoteDesktopActions.swift) 对首次同意、拒绝、锁定和系统错误分别返回状态。权限生效与否仍应在实际签名的包上验证。

## Android 被控端

1. 在共享页发起「开启共享」后确认系统 `MediaProjection` 屏幕录制请求。拒绝或取消时不会开始共享。授予后由 `HostCaptureService` 以前台服务运行，接收系统停止回调并清理会话、媒体与授权。选择共享声音时还需要录音权限，可采集的是系统允许录制的播放流。
2. 在「远端控制」设置中进入系统无障碍页，启用 QuietDesk 远端控制辅助服务。QuietDesk 独立显示 `isSettingChecked`（系统列表是否勾选）和 `isServiceConnected`（服务是否真的绑定）。已勾选但未连接时可在系统无障碍设置中重新开启服务。缺少生效的无障碍控制时，获得录屏许可仍可仅观看。
3. Android 13+ 的侧载 APK 可能遇到「受限制的设置」。从应用详情页的更多菜单选择「允许受限制的设置」，按系统提示验证身份，再返回无障碍设置启用服务。菜单位置随系统版本和厂商界面变化。
4. 实际注入需同时满足无障碍已连接、前台共享进行中、本机允许远端控制。撤销本机控制开关或服务解绑会停止新的注入并清理进行中的手势。共享开关的变化通知 Rust 会话并更新远端控制状态，服务的实际连接状态另在本机共享页显示。受控全局动作（含锁屏）和焦点文本经无障碍执行。

实现见 [HostSharingActivity.java](../android/app/src/main/java/local/quietdesk/mobile/host/HostSharingActivity.java)、[HostCaptureService.java](../android/app/src/main/java/local/quietdesk/mobile/host/HostCaptureService.java) 与 [QuietDeskAccessibilityService.java](../android/app/src/main/java/local/quietdesk/mobile/host/QuietDeskAccessibilityService.java)。iOS 当前是控制端，扫码的相机与局域网发现的本地网络声明见 [Info.plist](../ios/Info.plist)。

## 验证

[权限检查](../scripts/run-permission-checks.sh)、[下一步提示](../scripts/run-permission-next-step-checks.sh)、[Caps Lock 检查](../scripts/run-caps-lock-checks.sh) 与 [远端桌面动作检查](../scripts/run-remote-desktop-actions-checks.sh) 覆盖状态、刷新、事件恢复和权限结果的合成路径。真实 Mac 的 TCC/Automation 首次弹窗、拒绝后重试及升级签名延续，还有 Android 的录屏、受限设置、撤销和系统动作需在物理设备核对。现有构建和模拟器证据见 [构建与检查记录](../BUILD-AND-CHECKS.md)。
