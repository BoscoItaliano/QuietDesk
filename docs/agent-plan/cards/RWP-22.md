# RWP-22 Android 会话工具

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　移动 agent。**前置**　[RWP-15](RWP-15.md)、[RWP-18](RWP-18.md)。

**仓库入口**　`android/app/src/main/java/local/quietdesk/mobile/session`、`android/rust-jni`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 原生端订阅协商与撤销，绑定聊天、录制、预设、摘要和动作结果；通过系统文件选择器保存，进程重建后查真实会话状态。

## 专项验收

1. 旋转、通知结束、前台权限失效、保存目录撤回可恢复；拒录无输出，界面所示权限和被控端执行一致。

**回归起点**　`scripts/run-mobile-interop-checks.sh`、`scripts/run-android-account-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Android implementation and handoff

- Viewer entry points are **Operations → Display**, **Operations → More**, the device row in **Operations**, and **System shortcuts**. The applied stream result controls what the quality panel shows. The Android preset IDs describe the existing bitrate presets and travel only after capability agreement.
- The Android sharing page shows the live effective control state, chat consent, the summary grant and the current recording request. The recording notice includes a stop action in the sharing notification. The recording decision is tied to the exact local prompt and its permission ticket.
- The legacy pairing and account-desktop admissions continue through their existing authentication and approval routes. A permission revision belongs to one admitted connection. Standalone account files and the independent temporary-assistance path retain their own admission and capability sets.
- The recorder takes H.264 access units from the authenticated viewer session and writes separate MP4 segments with Android's NDK media muxer. The local monotonic arrival clock supplies the timeline. Segments start on a keyframe and split on discontinuity or a format change. Remote audio, microphone input and the independent cursor track are outside the exported clip. A cursor already composited into the captured picture is part of the video.
- Android's document tree picker exports accepted files and finalized recordings. The private staging copy permits another destination after cancellation or a provider error. Finalized recordings can be found again from a later session. An interrupted current segment can remain incomplete. A fragment with no positive timeline is discarded instead of appearing as a completed clip. The session and its consents are always established anew after process death.
- Power results describe the system submission. Android reports a lock submission only after Android's accessibility API accepts the call. An unavailable accessibility service keeps the host in view-only mode. Legacy responses and missing receipts preserve the unconfirmed state and any explicit error.

## Acceptance record

The baseline was `4d574da`. The Android branch was kept for parent review and local integration.

| Check | Role and environment | Evidence |
| --- | --- | --- |
| Preset and old capability behavior | Rust host/viewer duplex test, optional preset negotiated and omitted on the legacy path | `work/rwp22/quality-tested.log` |
| Frozen protocol and consent cases | Rust, frozen Swift/Rust samples. Permission epoch, bilateral chat, recording refusal and withdrawal, summary correlation and power outcomes | `work/rwp22/protocol-rust.log` |
| Closed accessibility service | Android 15 arm64 viewer → Android 15 arm64 host, two isolated AVDs, local TCP/TLS through adb forwarding, synthetic traditional pairing | `outputs/rwp22/evidence/host-view-only.txt` |
| Chat | Same pair, one-sided consent then both directions, followed by host withdrawal | `outputs/rwp22/evidence/chat-one-sided.txt`, `chat-host-received.txt`, `chat-viewer-received.txt`, `chat-revoked.txt` |
| System summary | Same pair, host grants Android version and architecture. Withdrawal closes the open result and removes access | `outputs/rwp22/evidence/summary-before-grant.txt`, `summary-granted.txt`, `summary-revoked.txt` |
| Files and system picker | Android 15 arm64 viewer → synthetic Rust H.264/TLS host. Cancelled the first directory picker, saved to Documents on retry, compared all 39 bytes | `outputs/rwp22/evidence/file-picker.txt` |
| Recording refusal | Android pair, app-private path checked using a debuggable package with an isolated application ID. The path was absent before the request, while waiting and after refusal | `outputs/rwp22/evidence/recording-denial.txt`, `recording-request.txt` |
| Approved recording and export | Android 15 arm64 viewer → fixed-IDR synthetic host. Home finalized the MP4 before the capture session paused. FFprobe reports 1,025 H.264 frames at 640×360 and 13.6887 s with one video track. FFmpeg decoded the clip and the exported file matched byte-for-byte | `outputs/rwp22/evidence/synthetic-sample.mp4`, `recording-media.json`, `recording-segments.txt`, `recording-picker.txt` |
| Android host start and stop | Android 15 arm64 viewer → Android 15 arm64 host. After host approval the host requested an IDR. The foreground notification stopped the recording. The resulting private MP4 decoded at 320×640 with 41 H.264 frames and a duration of 2.722 s | `outputs/rwp22/evidence/recording-android-keyframe.txt`, `recording-android-stop.txt`, `recording-android-media.json` |
| Write failure | The test replaced the private output directory with a fixture file. The viewer stopped the recording and the peer received the stop. The previous MP4 matched after restoring the directory | `outputs/rwp22/evidence/recording-write-failure.txt` |
| Orientation and notifications | Viewer rotated to display rotation 3 after the isolated AVD allowed app orientation requests. The sharing notification stopped recording and then ended a separate sharing connection | `outputs/rwp22/evidence/rotation-background.txt`, `recording-stop-notification.txt`, `sharing-stop-notification.txt` |
| Process restart | Force-stopped the isolated viewer after recording stopped. The host returned to waiting for a viewer. Android relaunched the viewer at its normal entry point and the finalized files remained in private storage | `outputs/rwp22/evidence/process-restart.txt` |
| Mobile interop and account regressions | macOS Swift fixtures, Rust JNI, synthetic account service and account identities. The first run exposed a regression when several desktop actions were queued. The correlated-receipt fix was checked by a second run | `work/rwp22/mobile-interop.log`, `baseline-mobile-interop.log`, `mobile-interop-recheck.log` |

The signed preview APKs are in `outputs/rwp22/delivery-android/`. Version 0.7.3 (25), the isolated application ID, ARM64 and Universal ABIs, signature v3, ZIP integrity, page alignment and the SHA-256 manifest were checked. The source archive inventory excludes the work tree, output directory and private signing materials. See `outputs/rwp22/evidence/package-verification.txt`.

The feature and maintenance commits are `a7653ab` (presets), `924da7e` (fixture codec metadata), `df4db9c` (file picker), `89a3a50` (receive pacing), `d1a5c44` (permissions and power), `0f1398e` (chat), `b2e7621` (summary), `c1b898d` (receipt correlation) and `c032396` (recording).

The complete mobile rerun passed 21 checks, followed by the Android account enrollment, account desktop and mapping checks, and synthetic device-ID authorization and rotation checks. The final Rust library suites passed 266 core and 16 Android JNI tests. The portable RWP-18 and registry suites passed 9 additional tests.

The endpoint library suites and Android application use existing protocol numbers and preserve the old Hello. Rust validates inbound wire values with the shared handlers. Runtime checks at Android's accessibility submission point and file provider are separate from wire validation because permission and resource availability can change while work is queued. Short-lived account and traditional pairing checks still belong to their existing admission owners.

The emulator checks cover Android 15 arm64. Android microphone and accessibility settings remained untouched. MediaProjection, notification and document access were granted through Android dialogs on the isolated AVDs where needed. A physical-device matrix, a real Android lock submission, an exhausted physical volume a platform-initiated MediaProjection revocation and revocation of a granted document tree are still pending. Playback covers H.264 video. The upstream cursor tracks, recorded audio, HEVC recording and codec transcoding remain outside this delivery.

For rollback, revert the feature commits in reverse order and rebuild the app. The branch introduces no server migration. Keep generated test keys, private test capture data and the APK signing keystore out of Git and source packages.
