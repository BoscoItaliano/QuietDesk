# Anonymous connection diagnostics

Each viewer process keeps a bounded observation of the most recently started viewer session. A newer attempt replaces the observation for display. The preview captures one JSON document and the save action uses those same bytes. Operating-system document pickers choose the destination. Closing the preview or canceling the picker creates no exported file.

| Platform | Open and save | Delete a saved copy |
| --- | --- | --- |
| macOS | QuietDesk menu bar icon → 后台与诊断偏好 → 匿名诊断报告… → 选择保存位置… | Finder selects the new file after save. Choose Move to Trash. For an earlier copy, go to the chosen folder in Finder. |
| Windows | 设置 → 隐私偏好 → 匿名诊断报告… → 确定 → choose a location and a new filename | Open the chosen folder in File Explorer, select the report and press Delete. |
| iOS / iPadOS | 设置 → 匿名诊断报告 → 保存… → choose a location in Files | Open the chosen folder in Files, press and hold the report, then choose Delete. |
| Android | 设置 → 匿名诊断报告 → 选择保存位置… | Use 删除此报告 in the save confirmation. The system Files app can also delete saved reports from the chosen location if the provider permits it. |

Version 1 permits platform, environment, state, the observed failure category, relative connection and first-frame times in milliseconds, RTT, control and media route types, codec, dimensions, selected capability flags, GPU availability and recent stage metrics. Free-form names, addresses, identifiers, timestamps, reasons and content stay outside the projection. A report can still describe a successful stage followed by a failure. Fields unavailable on the current platform or session are missing or null. GPU utilization is reported as unknown. Optional macOS stage windows contain the latest unscoped aggregate for each existing performance metric while 性能诊断 is enabled. The export flow leaves the setting as selected.

The first-frame boundary varies. macOS uses the data channel's successful frame callback, iOS the existing decoded-frame observer, Android its first-picture surface observer and Windows a successful Direct2D drawing transaction. Measurements include setup and callback scheduling through that boundary. They represent different observations across platforms. A decoded first frame can precede physical display output.

## Evidence and repeatable checks

Run `scripts/run-diagnostic-export-checks.sh` for a 20-connection loopback series and one early transport failure. The check uses a macOS arm64 host and viewer in one process, PSK TLS on IPv4 loopback, a fixed 320 × 240 H.264 keyframe and the actual VideoToolbox decoder. The underlying timings are measured with a monotonic clock. The fixture's video content and identifiers are synthetic. There is no account, remote desktop capture, clip content, API session or access grant. The output includes per-attempt times, a successful JSON report and a failed JSON report. The latter retains no first-frame time. The scope of this check is the typed exporter and the loopback callback boundary.

Physical Mac viewer → Windows host over one LAN and physical mobile viewer → Mac host via an experimental relay require dedicated machines. Record physical, VM, simulator and loopback as separate environment classes. Capture the session start, first-frame boundary, codec, route, display and versions along with each physical run. Use the same load and hosts for the before/after comparison. Record mobile initial connection, background/foreground and network interruption separately. Retain empty values where a counter is unavailable.

For a save-flow check on an isolated device, cancel both the preview and picker and verify the destination has no report. Then save, compare the file to the preview, delete through the platform entry above and verify that the chosen copy disappears. When the destination refuses writes, verify visible failure feedback and the availability of the original preview or a new attempt. The local run ledger under `outputs/rwp-03/` records which platform flows were executed.

The change introduces no protocol or persisted schema migration. Reverting the implementation commit removes the export entry points. Saved copies remain under the user's chosen locations and can be deleted there.
