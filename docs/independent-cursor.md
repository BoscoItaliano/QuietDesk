# 独立光标与首帧协商

视频内的指针要随整帧采集、编码、传输、解码和呈现。独立光标把指针从宿主视频中移除，控制端用本机即时位置与宿主提供的形状绘制。远端指针状态仍可用于校正位置。该能力与视频选用 UDP 或 TCP 分开协商，移动指针也不会把点击和按键改成不可靠消息。媒体路径见 [UDP / TCP 媒体](udp-tcp-transport.md)。

## 首帧流程

1. 宿主的 Hello 声明 `mediaTransportV1`、`independentCursorV1`。macOS 宿主还声明 `initialStreamNegotiationV1` 与 `initialCursorNegotiationV1`，短暂等待首条设置确认。
2. macOS、Windows、iOS 与 Android 控制端识别这些能力。macOS 按用户的本地即时光标设置选择，Windows 与 Android 通过同一 Rust Viewer、iOS 经 Swift 发送。初始 `StreamSettingsRequest` 同时带 `cursorRequestID` 和 `independentCursor`，使支持的 Mac 宿主能以不含指针的 ScreenCaptureKit 配置开始采集。
3. 宿主回 `CursorControl.status` 并以 `binding` 绑定会话 ID、媒体传输/编码代次和光标 epoch。接收端按实际提交的媒体代次接受形状与位置。Mac 画布在首帧已解码入队且画布挂载后应用绑定，已协商的首张静止画面也可生效。
4. 宿主超出初始等待、拒绝请求或不支持首帧协商时，使用它可提供的设置。支持独立光标的旧宿主可按独立 `CursorControl.request` 在媒体就绪后切换。当前 Windows 宿主走后一条路径。Android 被控端的画面来自屏幕投影，Rust Host 未对该平台声明独立光标采样。iOS 只做控制端。缺少独立光标能力时保留兼容的视频路径。

源码见 [Mac 会话](../Sources/QuietDesk/DeskModel.swift)、[Rust Viewer](../windows/core/src/viewer.rs)、[Rust Host](../windows/core/src/host.rs) 和 [iOS 会话](../ios/QuietDeskMobile/MobileViewerSession.swift)。

## 形状、通道和重新配置

`cursorControl`、`cursorShape`、`cursorPosition` 是 Wire 消息 29–31。请求、状态、媒体绑定和 PNG 形状用可靠 TCP。支持互动数据报时，位置可走 DTLS UDP，按序号与已提交的流状态校验。指针移动合并并保留停止前的最后位置，点击、按键和其他有序操作沿用可靠路径。会话退出、失焦、失去权限或暂停时清理待处理输入。

形状以 PNG、逻辑宽高与热点传递，像素宽高各最多 256，PNG 最多 256 KiB。位置是共享显示器内的归一化坐标。控制端区分形状修订与位置序号，拒绝旧代次和无效坐标。平台取不到系统形状时用通用指针。Retina 或 DPI 缩放通过逻辑尺寸和热点对齐。协议定义见 [CursorProtocol.swift](../Sources/QuietDeskCore/CursorProtocol.swift) 与 [cursor.rs](../windows/core/src/cursor.rs)。

Mac 宿主在会话中改光标模式时协调暂停、画质与恢复，调整 `showsCursor` 后等待新采集样本，再用匹配代次的关键帧提交。旧样本或失效回调不能完成切换。暂停时可记住目标模式，恢复后再验证配置。Windows 在 [host_cursor.rs](../windows/app/src/win/host_cursor.rs) 采集形状，在 [viewer_cursor.rs](../windows/app/src/win/viewer_cursor.rs) 应用本机光标。

## 移动控制端

- 虚拟触控板用指尖位移更新本地指针，支持轻点、拖动、滚动和手势，画布捏合/平移后仍按有效视频区域映射坐标。直触模式以点击位置为目标，可展开虚拟鼠标并通过其按键、指向和滚动操作。触控板模式也有按钮和滚轮辅助。仅观看、暂停或权限撤销时停止注入。
- iOS 用 UIKit 叠加 PNG 或通用形状，将远端逻辑大小和热点对齐到画布。外接指针可走协商后的相对鼠标。参见 [MobileInteractiveOverlayView.swift](../ios/QuietDeskMobile/MobileInteractiveOverlayView.swift) 与 [MobilePointerAids.swift](../ios/QuietDeskMobile/MobilePointerAids.swift)。
- Android 的 Rust Viewer 收到 Cursor 事件后，经 JNI 按形状序号获取 PNG。Java 的 `CursorOverlayView` 和 `TouchInputController` 更新画面叠层与本机交互。虚拟鼠标和按钮圆盘独立于解码 Surface。参见 [JNI](../android/rust-jni/src/lib.rs)、[CursorOverlayView.java](../android/app/src/main/java/local/quietdesk/mobile/session/CursorOverlayView.java)、[TouchInputController.java](../android/app/src/main/java/local/quietdesk/mobile/session/TouchInputController.java) 和 [VirtualMouseView.java](../android/app/src/main/java/local/quietdesk/mobile/session/VirtualMouseView.java)。

[光标检查](../scripts/run-cursor-checks.sh)、[Windows 互通](../scripts/run-windows-interop-checks.sh) 与 [移动互通](../scripts/run-mobile-interop-checks.sh) 覆盖初始请求、旧端回退、PNG 与流绑定等合成和回环路径。真实桌面静止首帧、不同 DPI、多屏/全屏、动画光标、物理触控和键鼠的观感需分别验收。参见 [构建与检查记录](../BUILD-AND-CHECKS.md)。
