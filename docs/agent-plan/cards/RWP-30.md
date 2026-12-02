# RWP-30 macOS 多会话与控制权

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Apple agent。**前置**　[RWP-13](RWP-13.md)、[RWP-18](RWP-18.md)。

**仓库入口**　`Sources/QuietDeskCore/MultiSessionPolicy.swift`、`Sources/QuietDesk/Sessions.swift`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 分别建模一人多窗口、同屏多观众与唯一输入持有者。
2. 共享采集源，按会话分配控制权限、游标和退出清理；默认沿用现有并发限制。

## 专项验收

1. 两个不同主控与一个附屏同时连接，只授权的一方能输入；切换主控释放修饰键。
2. 最后一人退出后采集停止。

**回归起点**　`scripts/run-app-checks.sh`、`scripts/run-connection-recovery-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## RWP-34 host integration

- Resolve geometry from the actual `HostSession.capturedDisplay`, final `ScreenStreamer.CapturePlan` and visible-frame transform. The capture pool groups matching display and sample formats. Canvas validity, viewport and cursor remain connection-scoped.
- `DeskModel.scheduleHostDisplayHotUpdate` commits display geometry and injector bounds after `switchCapture` succeeds. `applyHostVideoSettings` commits viewport mapping changes. For a committed mapping change, retire the superseded media, release the old surface state and increment the nonzero `canvasGeneration`. List-only updates, pure bitrate changes, and failed or rolled-back changes keep the committed generation.
- Supply `canvasBinding` in RWP-34 from the owning peer's `MediaSession.onPrepareStream`, which already provides the `MediaStreamID` used for cursor binding. Publish the matching geometry, generation and binding together in `VideoStreamState` under `DisplayControl.state` or a successful `.result`. Use a fresh media stream identity for changed geometry. Defer the collaboration announcement until that identity is known. The optional binding reuses the existing `CursorStreamBinding` JSON tuple of `sessionID`, `transportEpoch` and `codecEpoch`.
- Carry that frame's identity through the decoder and the `RemoteCanvas` presentation path. Open surface operations only when the frame actually presented exactly matches the host announcement. Exercise delayed old frames on an independent channel, reconnect and same-size display switches. Unbound video retains viewing, legacy mouse and separately authorized voice.
- Handoff and revoke release the previous holder's pen and touch. Geometry changes clear the layer and reject old-generation work. `HostSession.end` closes the connection's receiver and contacts. RWP-34 owns the capability offer and handlers. [Collaboration protocol](../../../protocol/Collaboration.md)
