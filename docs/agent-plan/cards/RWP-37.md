# RWP-37 Android 标注、手写笔、触控与语音

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　移动 agent。**前置**　[RWP-15](RWP-15.md)、[RWP-33](RWP-33.md)。

**仓库入口**　`android/app/src/main/java/local/quietdesk/mobile/session`、`android/rust-jni`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 区分手指、手写笔和鼠标，发送目标支持的轴；独立控制说话与系统音轨，映射多指与主机坐标，处理系统音频焦点。

## 专项验收

1. 真实手写笔测压力与取消，旋转时笔划不断点到其他屏；只看权限下能被允许标注、不能向远端系统点击。

**回归起点**　`scripts/run-mobile-interop-checks.sh`、`scripts/run-android-account-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Android viewer implementation

The regular viewer offers annotation, pen and touch after capability negotiation. Its annotation mode is independent of input control. Direct touch sends stable contact snapshots when the host grants touch and the viewer holds input control. Trackpad mode and physical mouse input still use the existing pointer controls. Supported stylus input carries normalized pressure and tilt. The renderer binds these surface lanes to a presented picture with the declared media identity and visible dimensions. Switching displays, rotating the viewer or losing focus ends the active gesture.

Push to talk requires the host's viewer-to-host grant and Android microphone access. Hold the control to capture and release it to stop. The reverse track and the existing system audio have separate controls and independent playback queues. Android focus loss, backgrounding and headset disconnect stop active audio. A fresh press starts a new microphone epoch. After local listening consent is withdrawn, inbound voice requires a newer host permission snapshot. The Android sharing host and the temporary assistance route retain their prior capabilities.

Run the shared contract and authenticated TCP/TLS fixture with `cargo test --locked -p quietdesk-core --test collaboration --test android_collaboration` from `windows/`. Build the test APK with `QUIETDESK_ANDROID_APPLICATION_ID=local.quietdesk.mobile.rwp37 scripts/build-android.sh arm64`, then run `scripts/run-android-collaboration-checks.sh emulator-PORT PATH_TO_APK` against an isolated Android emulator. The fixture generates Android MotionEvents for mouse, stylus and multitouch. It uses synthetic frame declarations and does not use a microphone, personal input, or screen capture. Physical stylus pressure, phone interruptions and physical audio routes require device acceptance.

Rollback the Android viewer integration as a unit. The reserved collaboration message and capability IDs remain in the existing wire registry.
