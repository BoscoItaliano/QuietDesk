# RWP-95 手机被协助与商用受管设备能力

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　移动 agent。**前置**　[RWP-28](RWP-28.md)、[RWP-48](RWP-48.md)、[RWP-63](RWP-63.md)。

**仓库入口**　`android/app/src/main/AndroidManifest.xml`、`ios/Info.plist`、`server/internal/devices`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 逐厂商评估受管 Android、专用设备与正式 OEM SDK；另外评估 iOS 系统提供的当次协助/指点、电视投屏与可采购配件。
2. 区分公开应用、OEM 授权与带外硬件。

## 专项验收

1. 按型号列远端观看/输入/解锁能否实测，撤销管理或停止广播立即失效。
2. 缺协议、签约或样机即交可采购条件与测试单。

**回归起点**　`scripts/run-mobile-interop-checks.sh`、`scripts/run-android-account-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Shipped entry points and authorization

- **Android personal device.** In Account → Temporary Assistance, choose **Share this Android screen**, then **Start sharing**. Choose view only, or explicitly choose control if Android has already bound the Accessibility service. Android then asks for MediaProjection consent for this start. Share the normal Android host connection details with the technician. Existing pairing and account host admission still apply. This entry disables audio, clipboard and file transfer for the current share. The assist-code viewer in the same screen uses the temporary-assistance relay. This Android host entry uses the existing Share transport and credentials.
- Android may continue an approved projection while the user switches apps. Use **Stop sharing** in QuietDesk or stop projection using Android system controls. The service handles system projection termination. Accessibility input checks that the device is interactive and its keyguard is clear at dispatch. Control remains optional and depends on the actual bound service. [Android MediaProjection](https://developer.android.com/media/grow/media-projection)
- **iPhone and iPad.** In Account → Temporary Assistance → Request help, use **Share this device’s screen** or **Field camera assistance**. Screen sharing uses the RWP-63 invitation, lease and signed ReplayKit extension. Confirm the technician in QuietDesk and start the system broadcast in person. The broadcast may continue when switching apps after arming. System stop, in-app stop or a change to the active account ends its authorization. Backgrounding before arming cancels the pending invitation. Field camera follows RWP-74, including its own camera permission, foreground lifetime and frozen-image 2D guidance.
- **Managed device assistance is disabled on both platforms.** RWP-48 resource/action authorization and managed inventory establish application access. OEM capture and input would still require independent device eligibility and platform grants. There is no OEM SDK route in the apps and no mobile remote unlock or silent wake route is introduced.

## Vendor and procurement matrix

| Candidate and exact hardware to request for the lab | Viewing | Remote input | Unlock | Procurement and test prerequisites |
| --- | --- | --- | --- | --- |
| Ordinary Android, Pixel 9 AVD profile / Android 17 (API 37) | MediaProjection after system consent | Optional via bound Accessibility on an unlocked device | Disabled | Physical Pixel on a supported Android release for capture, touch and lock-screen acceptance. |
| Ordinary iOS, iPhone 17 Pro / iOS 26.5 simulator runtime | ReplayKit disabled in the simulator; device build requires app and broadcast extension provisioning | QuietDesk view-only | Disabled | Two lab Apple devices, tester-owned provisioning, shared App Group and a system-trusted account endpoint. Run RWP-63 interruption and extension checks on hardware. |
| Samsung Galaxy XCover7 Pro lab candidate | QuietDesk OEM path disabled | QuietDesk OEM path disabled | Disabled | Ask Samsung to confirm the exact SKU, Android/Knox version and supported capture/input modes; obtain SDK native libraries and a Knox development/partner entitlement, matching signed app authorization and an isolated supported Android Enterprise enrollment. [Knox remote control](https://docs.samsungknox.com/dev/knox-sdk/features/mdm-providers/device-management/remote-control/remote-control/) · [Knox Android 15+ authorization](https://docs.samsungknox.com/admin/knox-platform-for-enterprise/knox-service-plugin/kbas/kba-1674-how-to-authorize-remote-control-permissions-for-android-15-and-higher/) |
| Zebra TC58 lab candidate | QuietDesk OEM path disabled | QuietDesk OEM path disabled | Disabled | Confirm the exact SKU, OS, MX and agent versions, support entitlement, and any redistribution/interface agreement. Zebra documents remote support in its own console. [Zebra DNA Cloud](https://techdocs.zebra.com/zebradna/4-2/usage/) |
| Datalogic Memor 35 lab candidate | QuietDesk OEM path disabled | QuietDesk OEM path disabled | Disabled | Confirm exact firmware, Connect licensing, and availability of a supported redistributable interface and app signing requirements. Datalogic documents viewing and control in its own console. [Datalogic Connect](https://docs.connect.datalogic.com/docs/connect/tutorials/web-application/device-visibility/device-list/mobile-computers) |
| Supervised iPhone/iPad and Apple TV 4K | A separately provisioned QuietDesk app can use the personal ReplayKit flow if policy permits. AirPlay mirrors to a compatible receiver as a separate system flow. | FaceTime lets eligible participants point or draw on a shared screen and request control separately. Availability depends on OS and region. QuietDesk has no integration. | Disabled | Obtain lab supervision, approved profiles, a paired receiver and compatible display if testing mirroring. [FaceTime support](https://support.apple.com/guide/iphone/request-give-remote-control-a-facetime-call-iph5d70f34a3/ios) · [AirPlay support](https://support.apple.com/en-us/102661) |
| Dedicated kiosk or out-of-band capture accessory | QuietDesk vendor path disabled | QuietDesk vendor path disabled | Disabled | Confirm physical video-out and content protection with the exact handset, dock and capture accessory. Apple documents supported USB-C video-out models and a USB-C Digital AV Multiport Adapter candidate. Keep the accessory and its operator access in a separate lab security boundary. [Apple wired displays](https://support.apple.com/105099) |

For each procured SKU, record the hardware, OS, enrollment type, signed package and server authorization. Attempt viewing and input before enrollment, with view-only authorization, with control authorization, after in-session management revocation, after local stop and after network isolation. Record the last media and accepted-input times, both endpoint statuses and whether a stale invitation reconnects. Verify that input fails at the lock screen and while the display is off. Repeat Android tests for full display and single-app capture, and repeat iOS interruption, lock, foreground/background and extension stop tests from RWP-63.

Revert the RWP-95 feature commit to roll back the entry points and lifecycle changes. Existing invites, device credentials and account records require no migration.

## Verification

The isolated arm64 Android APK was built and installed with the RWP-28 fixture application ID. APK signature, package integrity and version 0.7.3 (25) were checked. A loopback test account on the Pixel 9 AVD exercised the new entry, system projection denial, single-app approval, background foreground-service lifetime and stop from the visible notification. The system confirmed no active projection after stop. A second temporary-account run created an invitation, waited for the synthetic guest to approve it, decoded the guest's frame in the Android app and revoked the invitation when the viewer went to the background. The separate Android keyboard-withdrawal fixture did not finish; live Accessibility and lock-screen input still need physical-device verification. The iOS simulator app and broadcast extension built for arm64 and x86_64, and the app launched on an isolated iPhone 17 Pro simulator. This package uses simulator signing settings. The macOS broadcast fixture passed consent, replay, restart, rotation, H.264 and peer negotiation checks.

The loopback account fixture passed temporary-assistance scoped relay, managed machine credentials and organization-grant checks. The mobile protocol fixture exercised a temporary account and synthetic frames, plus denial, timeout, sign-out, control withdrawal and lease expiry. It used the cached RWP-28 native probe and macOS mobile test client with the current Go server.

The evidence logs are in `work/rwp95/`. Physical phones, OEM licenses and enrolled devices were unavailable for this run.
