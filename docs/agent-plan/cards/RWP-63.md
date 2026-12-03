# RWP-63 iPhone/iPad 发起仅观看共享

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　移动 agent。**前置**　[RWP-01](RWP-01.md)、[RWP-03](RWP-03.md)。

**仓库入口**　`ios/QuietDeskMobile.xcodeproj`、`ios/Info.plist`、`ios/QuietDeskMobile/MobileCoreSession.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. iOS 17 基线验证系统启动的 ReplayKit 广播，按新 SDK 可用性另评 ScreenCaptureKit；短期绑定本次主控。
2. 先试签名、扩展内存和 IPC，再做接收端和系统停止回调。

## 专项验收

1. 两台真机启停、来电、锁屏、杀主应用、撤回授权；停止后不再有帧或音轨。
2. 个人重签与正式分发分别验证。
3. 公开第三方能力为观看和指导。

**回归起点**　`scripts/run-mobile-interop-checks.sh`、`scripts/run-android-account-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## iOS 入口与签名

- 打开「账号 → 临时协助 → 共享此设备屏幕」。领取技术员提供的码，或生成码给技术员在 Mac 的「临时协助」中领取。在 iOS 现场核对技术员并点「同意仅观看」，再从系统广播面板确认开始。停止入口在 QuietDesk 及系统录屏指示／控制中心。重新连接需新的邀请及两次现场确认。
- 广播扩展使用同一临时协助中继、配对凭据及租约。应用只交给扩展本次邀请的随机访客凭据。扩展续租且只发送视频。广播未启动、已暂停、暂时收不到新画面、正常结束及授权失效均有各自的提示。ReplayKit 可能遮挡受保护区域，缺少公开的逐帧保护标记。已有观看端暂停时会保留最后一张已接收的画面。
- 设备包仍默认未签名。正式签名时，主应用与 `<主应用 ID>.broadcast` 扩展需要同一团队授权的同一 App Group。构建时设置 `QUIETDESK_MOBILE_BUNDLE_ID`、`QUIETDESK_BROADCAST_GROUP` 与 `QUIETDESK_BROADCAST_ENTITLEMENTS=Broadcast.entitlements`，为两个 target 分配对应的描述文件并启用签名。个人重签须保留扩展并实际取得 App Group 授权。缺少扩展或容器时，仅观看入口显示不可用。
- 当前入口要求账号服务器使用系统信任的 HTTPS。配置了自定义证书指纹的账号服务器，需等广播扩展接入同一指纹信任链后使用此入口。
- `scripts/run-ios-broadcast-checks.sh` 在本机隔离目录检查一次性同意、停止与重连、旧端能力协商和合成画面的旋转及 H.264 编解码。签名安装、真实系统广播状态、来电、锁屏、杀主应用、授权撤回和扩展峰值内存仍按上面的真机矩阵验收。
- iOS 17 基线保留 ReplayKit。Apple 的 iOS ScreenCaptureKit 样例要求 iOS 27 及以上，本次 Xcode 26.6／iOS 26.5 SDK 的构建证据仅覆盖 ReplayKit。可通过撤去广播 App Group 配置关闭共享入口。[Apple ScreenCaptureKit 样例](https://developer.apple.com/documentation/screencapturekit/capturing-screen-content-on-ios)
