# RWP-74 手机现场摄像协助与 AR 标注

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　移动 agent。**前置**　[RWP-33](RWP-33.md)、[RWP-40](RWP-40.md)。

**仓库入口**　`ios/QuietDeskMobile`、`android/app/src/main/java/local/quietdesk/mobile/session`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 现场人员扫码同意后选后摄，支持语音、冻结画面、平面标注；再用受支持的空间跟踪给标记绑定实物，追踪丢失显示需重新定位。

## 专项验收

1. 镜头移动、旋转、暗光与断线分别验；平面标记不能宣传为空间锚点。
2. 系统撤回相机后两端同时显示停止。

**回归起点**　`scripts/run-mobile-interop-checks.sh`、`scripts/run-android-account-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**外部条件**　先在隔离环境验证本卡所需的系统接口、设备、发行身份或供应商条件，交付可行组合与证据，再开启相应功能。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## 当前覆盖与验收

- macOS 从账户页打开「临时协助」并生成邀请。现场人员在 iOS 的「临时协助 → 现场摄像协助」扫码或手输协助码，也可生成协助码供技术员领取。核对技术员身份、选择后置镜头并同意后才开始采集和传输现场画面。需要受 iOS 系统信任的 HTTPS 账号服务以及已启用的临时协助中继。
- iOS 端可切换后置镜头、冻结当前帧及恢复实时画面。冻结后技术员点击画面放置二维标记，手机显示对应位置。恢复实时、换镜头、关闭或断线都会清理画面和标记。手机可另外启用双向按住说话，每端依系统麦克风授权收音。后台退出、权限失效和中断结束本次共享。重连需走新邀请并再次同意。
- 协议沿用能力 `localCamera`、`annotation`、`talkToHost`、`talkToViewer`。使用已有 `cameraControl` 和 `cameraJPEG` 信令。轮换 UUID 区分冻结和实时帧，冻结授权由会话权限修订号绑定到当前画布。持同一共享码的旧技术员端若未协商摄像头能力会收到协助结束。二维码内容是 `quietdesk-assist:` 加账号服务生成的 16 位 ASCII 协助码。旧版连接二维码、普通临时会话以及 ReplayKit 的消息格式保持兼容。
- 运行 `scripts/run-field-camera-assistance-checks.sh` 可在隔离 macOS bundle 中验证合成亮光/暗光横竖画面、陈旧帧隔离、冻结画布标记/清除、撤权、连接超时、语音授权和 ASCII 握手。运行 iOS Simulator 构建验证产品入口编译。真实 iPhone 镜头移动、暗光曝光、物理旋转、权限撤回、按住说话对讲及公网中继验收须在受控设备上验证。当前覆盖二维标注。空间锚点和追踪恢复暂未提供。
- Android field users can select **现场摄像协助** from **临时协助**, scan or enter a technician invitation, or create a code for the technician. They confirm the technician and choose a rear camera before sharing. Freeze enables two-dimensional technician marks. Resume or lens changes replace the stream and remove the previous image and marks. Returning from the background requires a new invitation and consent. Android field-camera sessions start with viewing only. When both voice directions are negotiated, the phone user can explicitly enable two-way voice. Each endpoint captures its microphone only during a fresh hold with system permission. Returning from the permission prompt requires another hold. The technician can opt out independently. Disabling or declining voice leaves the camera and frozen marks available.
- Run `scripts/run-field-camera-assistance-checks.sh android` with the `local.quietdesk.mobile.rwp74` APK installed on a disposable API 35 Android emulator named `QuietDesk_RWP74`. Use a synthetic rear source such as `-camera-back emulated` with `-camera-front none`. Leave emulator audio enabled for the voice cases and omit `-allow-host-audio` so Android receives zero-filled virtual microphone samples. Set `QUIETDESK_FIELD_CAMERA_SERIAL` to its emulator serial if it differs from `emulator-5568`. The fixture resets this application's emulator data, uses a local account service and ticketed relay, and passes Camera2 JPEGs through the existing Mac technician decoder. It checks invitation refusal, app camera permission refusal, the device camera privacy switch, and mandatory new consent after returning from the background. The live cases check that the frozen JPEG and its mark survive the Mac watchdog interval and that resuming clears the old canvas. Legacy viewer modes omit the voice capabilities and exercise the camera-only route. The voice cases verify microphone refusal, local regrant with a fresh press, a new invitation without retained voice consent, and bidirectional audio through Android AudioRecord/AudioTrack and Rust Opus, plus the Mac field viewer's Apple Opus encoder/decoder with synthetic input and a test playback sink. Physical cameras, real microphones and speakers, hardware routing, and public relay routes require separate acceptance.
- 回退可整体 revert RWP-74 功能提交，现有邀请、账号数据及协议号码无需迁移。
