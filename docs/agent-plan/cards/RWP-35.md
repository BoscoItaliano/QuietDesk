# RWP-35 Win32 标注、通话、压感与触摸

[派工表](../dispatch.md) · [技术约定与验收矩阵](../acceptance.md) · [范围与来源](../coverage.md)

**主责**　Windows agent。**前置**　[RWP-31](RWP-31.md)、[RWP-33](RWP-33.md)。

**仓库入口**　`windows/app/src/win/canvas.rs`、`windows/app/src/win/audio.rs`、`windows/app/src/win/inject.rs`。路径相对于 QuietDesk 根目录，先检查现有调用方和目标平台的真实入口。

## 实施与交付

1. 将画布、麦克风与笔/触控数据接入现有会话；多指接触绑定显示器，区分观看标记与系统输入，焦点丢失时统一抬起。

## 专项验收

1. 在触摸应用与绘图软件分别验证双指缩放、压力曲线和抬笔。
2. 撤销输入后语音/观看仍按各自授权工作。

**回归起点**　`scripts/run-windows-interop-checks.sh`、`scripts/run-windows-wine-checks.sh`。按本卡的主被控组合补充专项验证，新平台还需运行自己的构建和真机用例。

**交回**　提交本卡实现或实证已有的结论、实际测试环境和证据路径、未验范围、回退办法、本地 main 收录的提交。开发遵循仓库 AGENTS.md，推送和发布由负责人另行安排。

## Windows implementation

- The sharing window's session tools grant annotation, pressure pen, multitouch, and each voice direction independently. The session tools operate on the current tools participant selected by the existing host scheduler. A view-only participant can receive the annotation grant. Pen and touch additionally require that participant's input grant. Regranting input after withdrawal requires the host to enable pen and touch again.
- In the viewer's **More actions** menu, **Annotate picture** enables left-button marking and **Clear annotations** clears the marks. The host draws approved marks in a local nonactivating overlay when Windows reports capture exclusion. The viewer only accepts coordinate actions on a successfully presented picture bearing the announced media session ID, transport epoch and codec epoch. A new binding has a new canvas generation.
- Windows pointer messages carry pen pressure, supported tilt and distinct touch contact IDs. The host uses the Windows synthetic pointer API on the shared display. Losing the target, losing control, changing canvases, cancelling input and contact timeout release active contacts. Hold-to-speak uses the default Windows communications capture endpoint and its own Opus epoch in each direction. The viewer enables outbound F8 and inbound playback separately under **More actions**. The host controls each direction from session tools. Releasing F8, leaving the speaking window, withdrawing the direction or ending the session stops local capture. Withdrawal of keyboard and mouse control leaves a separately granted voice direction available.
- The annotation and pointer paths reuse the RWP-33 packet validator, sequence tracking and session permission gate. The host's actual foreground window and current monitor bounds are checked at the native submission point because they can change after a wire packet is accepted. The viewer's command check compares its presented media identity with the committed stream, and the host's ingress check compares the canvas generation with its current binding.

## Verification and rollback

The local tests use paired in-process Rust control sessions with synthetic frames, contacts and Opus packets. They cover a view-only annotation grant, mismatched canvas and codec epochs, grant withdrawal, two contact IDs, pen pressure and tilt, release on control withdrawal, independent voice directions and stopping playback on local withdrawal. The loopback does not start native input injection or open a microphone.

Physical Windows acceptance still needs a two-finger gesture in a touch app, pressure/tilt and pen-up in a drawing app, focus and monitor changes during held contacts, overlay capture exclusion, and microphone activation, release and audible cutoff on both architectures. The Wine container requires an available Docker daemon. No personal VM was used.

To roll back, revert the voice, fine input and annotation commits in that order and rebuild the Windows app. The changes use existing capability and permission IDs and require no server migration.

The implementation commits are `f6e7379` (annotation), `683178f` (pen and touch), and `e54b180` (voice). The synthetic control-session evidence is in `work/rwp35/voice.log`. The regenerated Swift and Rust fixtures passed in both directions, including the legacy canvas JSON shape and exact media binding, in `work/rwp35/swift-rust.log`.
