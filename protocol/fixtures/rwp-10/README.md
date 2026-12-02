# Rust viewer quality fixtures

`selections.json` pairs each host advertisement, decoder/display report and
user ceiling with the selected settings and codec. It uses the Android JNI
capability shape and the same selector invoked by the Windows viewer. The
120 fps example is a policy fixture for a decoder that can supply that rate.
The Windows Media Foundation and Android SurfaceView paths currently cap
requests at 60 fps.

The viewer uses the existing `hevcVideoV1`, `extendedVideoSettings`,
`highRefreshVideoSettings` and `higherFrameRateVideoV1` Hello flags and
the existing settings request/result. An absent codec means H.264, and an
absent chroma value means 4:2:0. The Rust host may also send
`maximumVideoSettings` with its configured ceiling. A Hello without it keeps
the flag-derived limits, and the host still applies its own limits when it
receives a request. Both renderer paths currently consume 8-bit 4:2:0. The
Android decoder check decodes the bundled 128×128 Main-profile sample to a
private Surface before offering HEVC. It uses the normal decoder configuration
and waits for the opening picture without a second access unit or an end marker. Its rate limits come from MediaCodec,
with the existing 60 fps application ceiling. An unavailable AVC decoder is omitted. A created AVC decoder with unavailable metadata retains the legacy request limits. The Windows canvas reads the
current mode of the window's monitor. The Android Activity reads its current
display mode before starting the JNI session.

The Rust viewer loopback test pairs an unknown settings reply with a confirmed
H.264 fallback, a subsequent picture, a manual setting update, and cancellation.
The recovery attempt is scoped to the authenticated connection. A reconnect
starts with the latest user choice and a fresh host advertisement.

Run the focused tests with `cargo test --locked -p quietdesk-core --lib viewer::`
from `windows/`. Use the Windows and mobile interop scripts from the repository
root for the wider regressions. To roll back the feature, revert the RWP-10 changes. There is no persistent capability or settings migration.

The HEVC sample is a synthetic FFmpeg `testsrc2` picture, encoded with
`libx265`, Main profile, 128×128, one frame, `-tune zerolatency`, and
`keyint=30:min-keyint=30:scenecut=0:info=0:pools=none:frame-threads=1`. The packaged Annex B sample
contains its VPS, SPS, PPS and IDR NAL units with four-byte start codes.
