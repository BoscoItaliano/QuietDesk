# RWP-42 display mode matching and headless feasibility

## macOS session mode

On the sharing Mac, expand the incoming session and choose **匹配本机显示模式…**. The session must support live display updates and the host and organization policy must allow remote control. Screen lock, a pending capture reconfiguration, session effects, and an active quality probe make matching unavailable. QuietDesk uses the active stream's encoded dimensions and frame-rate target to score Quartz desktop modes. The prompt presents the proposed backing-pixel dimensions, HiDPI logical size where applicable, and the reported refresh. An unknown refresh stays unknown. A selected display refresh is a monitor mode, independent of frame cadence and encoder throughput.

One incoming session can own a temporary change across the desktop. Other viewers may keep watching. The existing display refresh path is responsible for reopening capture and rebinding the input surface. The mode can be restored from the owning session and expires after 30 minutes. Ending that session stops its capture before attempting restoration. Switch-away and capture-failure paths also release ownership. Cleanup compares the live topology and mode with those recorded after the proposed change. An observed detach, replacement, or local display change invalidates the lease, including when the output later returns. The comparison is conservative because Quartz does not offer an atomic compare-and-set with System Settings.

QuietDesk uses public Quartz configuration transactions with app-only scope. Apple documents reversion to the login session's display settings at application termination. There is no disk journal that might reapply a stale mode at the next launch. Verify that this scope behaves as expected after an actual forced process exit, including after a later user change. Mirrored targets are ineligible. With multiple online displays, matching keeps the selected display's logical dimensions fixed, avoiding a resize that could reposition neighboring displays.

- [Quartz mode enumeration and transactions](https://developer.apple.com/documentation/coregraphics/quartz-display-services)
- [Application-only display scope](https://developer.apple.com/documentation/coregraphics/cgconfigureoption/forapponly)

## Windows mode inspection

Run `quietdesk-wincheck.exe display-modes --edge 1920 --fps 30` within the interactive Windows desktop. It enumerates active outputs through the host's GDI topology, reads current and driver-enumerated modes through `EnumDisplaySettingsW`, and accepts candidates only when `ChangeDisplaySettingsExW` returns success under `CDS_TEST`. Candidates retain current orientation and color depth and omit interlaced modes. It reports physical pixels, effective DPI where available, current mode, eligible modes, and the closest match for the requested edge and refresh. `NO_ACTIVE_OUTPUT` indicates an empty GDI inventory. A missing matching mode, unknown fields, and a failed topology query are distinct results.

The Windows writer and crash recovery are outstanding. GDI has a temporary mode flag but offers no documented lifetime binding to the process or session owner. A future writer needs local confirmation, stable target identity and a recovery mechanism that can distinguish a still-owned change from a subsequent user change, including after an unexpected host exit. The diagnostic command only uses the test flag. [Windows display mode API](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-changedisplaysettingsexw)

## Headless outcomes and distribution

- macOS ScreenCaptureKit exposes capturable displays. The existing host intersects those with active Quartz displays. An empty intersection is a capture-unavailable result. Permission failure remains a separate error. An externally provided output still has to appear in this capture inventory. Public Quartz mode APIs work with existing outputs. They do not provide a documented virtual desktop creation API. [ScreenCaptureKit shareable displays](https://developer.apple.com/documentation/screencapturekit/scshareablecontent/displays)
- On Windows, GDI and desktop capture also require an active desktop output. A dummy HDMI/DP adapter or an installed vendor-signed virtual display may provide an output, subject to the GPU, driver, and interactive desktop. A real IddCx indirect display device would be a separate driver package. Shipping one requires signed distribution through the Windows hardware dashboard and the applicable driver certification and distribution policy for the targeted systems. Attestation, HLK certification, Windows Update distribution, and test signing have different eligibility. No driver package is part of RWP-42. [IddCx overview](https://learn.microsoft.com/en-us/windows-hardware/drivers/display/indirect-display-driver-model-overview) · [Driver signing options](https://learn.microsoft.com/en-us/windows-hardware/drivers/dashboard/driver-signing-offerings)

## Reproduction and physical acceptance

Swift checks are named `Session display mode` in `QuietDeskChecks`. The Rust selection tests run with `rustc --edition 2024 --test windows/app/src/display_modes.rs`. The synthetic cases cover missing output, HiDPI and physical pixel selection, constrained layouts, unlisted timings, competing owners, ordered restore, unplug and reattach, manual changes, and backend rejection. The macOS development machine was queried read-only with System Profiler. A system-reported rate is inventory only.

Physical acceptance still needs a macOS forced-exit/relaunch test, mixed-DPI and monitor hot-plug tests, local confirmation with an active controller, manual mode override, and encoder/input continuity across apply and restore. For Windows, build and run the mode inventory in an interactive desktop, including a true headless boot and an externally provided output if one is available. Measure 120 Hz display timing and 120 fps delivered video separately on appropriate hardware.

Rollback is a revert of this change. During a macOS session the owner can use **恢复原显示模式** while the lease remains valid. Quartz holds the change at app-only scope.
