# Session peripherals

These capabilities are advertised by the native macOS desktop app. They use the
authenticated desktop control connection and require negotiated session permissions.
Organization and desktop-only scoped sessions do not advertise these capabilities.
Windows, Linux, iOS, Android, browser sharing, and the Mac Assist helper currently
do not advertise either capability. Older peers continue their existing session.

## Camera

Capability 12 uses message 64 for JSON control (`action`, `id`) and message 65
for one frame (16 UUID bytes followed by JPEG). The host sends `started` only
after its local device picker and confirmation. The viewer sends `ready` to
allow the next frame. JPEG is limited to 96 KiB and 640 pixels per side, at up
to five frames per second. The track contains video only. Each start uses a
different UUID. `stopped` may come from either peer, and `failed` closes a
failed track. With no progress for four seconds either side ends the track.

## PDF printing

Capability 13 uses JSON control message 66 (`action`, `id`, optional
`outcome`) and file message 67. The host sends an `offer` with a fresh job
UUID. Each file message prefixes its existing clipboard file-transfer message
with the 16 UUID bytes and one byte for the original kind. The restricted
transfer instance uses the existing file offer, approval, file I/O, counters
and acknowledgements. It has no system pasteboard binding. In flight, the same
authenticated session must still grant `filesToViewer`. Admission restricts
each job to a single regular PDF, at most 64 MiB, with a name of at most 120
UTF-8 bytes. The receiver validates the offered basename before receiving the
file and binds the file entry to that exact name. A session accepts one job at
a time and the viewer app has one system print sheet at a time.

The viewer explicitly accepts the file and separately opens its system print
panel. Transfer completion confirms receipt of bytes. `submitted` reports
that the viewer system returned success submitting to the spool, while
`finished` covers another successful print-panel outcome such as saving.
Neither status represents paper output. Either side can send `cancelled` or
`failed` to end the job. Ending an unsubmitted job closes any print panel
and removes its transfer directory when file I/O has stopped. A job already
handed to the platform spool is managed by the platform queue.

## Reproduction and remaining acceptance

- Build the native app and use two consenting Macs. In **本机共享**, expand the
  inbound session and select **选择并共享摄像头…**, choose a device, and click
  **批准并开启**. The host has a floating status panel that changes from
  **正在开启摄像头** to **正在共享摄像头** and has
  **立即停止**. The viewer gets **等待远端摄像头画面** followed by **远端摄像头**.
  Switch devices, stop from each side, and test a device becoming disconnected
  or busy, system camera permission removal, screen lock, privacy curtain and
  reconnect. The viewer's session settings show **当前会话不可用** for unsupported
  combinations. Reconnect requires another local start.
- With the existing file grant enabled, choose **选择 PDF 交给控制端打印…** under
  the same host session. The viewer sees the file name and size with **接收 PDF**
  and **拒收**. Accept, then choose **打开系统打印面板…**. Check cancel in the
  sheet, cancel or disconnect from the host, turn off the file grant, and
  retry from a new selection. The host sees **PDF 已传输 · 等待控制端打印**
  until rendering or printing ends. The viewer receives **PDF 已接收 · 可以打开系统打印面板**
  before opening the sheet. The final host spool status is prefixed
  **控制端报告：**. The viewer's session settings show **当前会话不可用** when
  permission or negotiation is missing.
- Run `scripts/run-mac-session-camera-checks.sh` and
  `scripts/run-mac-session-pdf-print-checks.sh`. Set
  `QUIETDESK_CHECK_BUILD_DIR` to an existing scratch path for the same checkout
  to reuse Swift artifacts. The checks drive the production session handlers and
  workflow actions with synthetic JPEG, temporary PDF, and a fake print panel.
  Native device picking, visible state across Spaces, system permission dialogs,
  real print sheet, print queue and paper output need physical acceptance.
- For a backout, revert the PDF feature commit first if both features are being
  removed, then revert the camera visibility fix and the camera feature commit. Neither adds persisted grants
  or modifies existing credential records.
