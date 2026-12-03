# RWP-90 media presets and validation

On the macOS viewer, open the session toolbar's 画质 menu or the quality section of the session settings. The active session supplies the format capabilities. 清晰办公 prioritizes HEVC 4:4:4 with a 2560-pixel long edge and 30 fps cap. 高刷流畅 prioritizes 4:2:0 in a 2560 × 1440 / 120 fps class when available. It uses the 1920-pixel class when the session is limited to 60 fps or below. 设计渐变 targets a 3840-pixel long edge at up to 60 fps. It requests HEVC Main10 P3/PQ only when the host advertises it and the local decoder passes the existing probe. When PQ is unavailable it can use SDR 4:4:4 if both ends support it. HEVC falls back to H.264 when the usable peer path requires it.

The quality receipt shows confirmed dimensions, the codec observed on the decoded frame, stream chroma, decoded SDR or PQ, viewer SDR tone mapping when used, configured encoder frame-rate cap, target bitrate, and the local screen's reported refresh limit when available. It shows the applied audio track after an active audio status. The macOS viewer uses Opus 48 kHz stereo. The preset sends no changes to audio enablement or independent cursor selection.

The presets reuse the RWP-11 codec paths, the RWP-45 Main10 profile and SDR tone mapper, and the existing negotiated preset identifier. The macOS viewer reads the optional Windows host budget from the Hello message. Older peers without the field use their existing capability flags. Manual presets retain a selected ceiling in the connection record after confirmation. Adaptive changes fit within the session ceiling. Reconnecting to a lower-capability peer temporarily lowers the request. Existing custom settings and legacy connection records remain usable.

RWP-03 diagnostic exports can accompany physical runs. Capture the anonymous stage measurements under 性能诊断 and summarize available counters with `scripts/analyze-performance.py`. Keep codec/refresh profiles, route, source movement, displays and environment class with the run. Compare capture, encode, network, decode and enqueue observations separately. The display enqueue timestamp precedes physical presentation.

## Reproducible offline measurements

Run `python3 scripts/run-quality-preset-media-checks.py work/rwp90/fixtures --videotoolbox` on macOS with FFmpeg and FFprobe. Omit the flag for the software fixtures alone. The script generates colored 5×7 fine text, a moving test pattern and a synthetic 10-bit gradient. The independent FFmpeg decoder compares against a common 10-bit 4:4:4 reference. The PQ fixture verifies the elementary stream's P3-D65, PQ, BT.709 matrix, full-range and 10-bit signals.

Measured on Apple M2 Pro arm64, macOS 26.5.2 (25F84), FFmpeg 8.1.2. Short-file Mbps includes headers and container overhead where used. Encode and decode/compare are whole-process wall times including source reads, conversion, process startup and analysis. The frame budget is derived from the source cadence.

| Fixture and variant | Decoded / input | File Mbps | PSNR avg (dB) | Encode / decode+compare (ms) | Frame budget (ms) |
| --- | ---: | ---: | ---: | ---: | ---: |
| Office · HEVC 4:2:0 | 18 / 18 | 0.635 | 28.68 | 59.0 / 48.1 | 33.33 |
| Office · HEVC 4:4:4 | 18 / 18 | 0.736 | 32.08 | 62.9 / 49.5 | 33.33 |
| Motion · H.264 4:2:0 | 36 / 36 | 0.405 | 31.17 | 66.4 / 67.3 | 8.33 |
| Motion · HEVC 4:2:0 | 36 / 36 | 0.530 | 32.26 | 69.0 / 67.7 | 8.33 |
| Gradient · HEVC SDR | 24 / 24 | 0.271 | 56.87 | 51.6 / 42.0 | 16.67 |
| Gradient · HEVC Main10 PQ | 24 / 24 | 0.112 | 53.15 | 53.5 / 43.6 | 16.67 |
| 1080p60 · H.264 VideoToolbox | 12 / 12 | 13.056 | 41.95 | 556.6 / 448.4 | 16.67 |
| 4K60 · HEVC VideoToolbox | 12 / 12 | 59.807 | 42.67 | 1600.7 / 1611.9 | 16.67 |
| 1440p120 · HEVC VideoToolbox | 12 / 12 | 35.566 | 40.52 | 813.9 / 743.3 | 8.33 |

The Office fixture gained 3.41 dB average PSNR and 4.82 dB on Cr with 4:4:4, using 16% more file bytes. Motion and gradient rows used different codec paths or sample domains. Their scores characterize these specific encodes. The 12-frame hardware-encoder cases establish bitstream output and independent decode at the source settings. Network bandwidth, glass-to-glass latency, physical frame presentation, power and cursor motion latency are unknown for these cases.

The separate UDP impairment loopback decoded 241 of 241 frames at a measured callback p95 of 3 ms on a clean link. At 2% injected random packet loss it decoded 240 of 241 at p95 6 ms and held 12 Mbps. With an injected bottleneck it decoded 385 of 437 at p95 252 ms and settled at 3 Mbps / 30 fps. These figures cover the synthetic transport boundary.

## Scope, remaining acceptance and rollback

- The local session checks cover capped preset negotiation, coalescing, low-end H.264 fallback, hidden state after view permission withdrawal and record round trips. RWP-03 export also passed its 20-attempt loopback and failure fixture. The video samples exercise actual VideoToolbox encode/decode and the independent cursor checks remain part of the existing capture and media suites.
- The Core Audio round trip distinguishes a left 440 Hz marker from a right 880 Hz marker. macOS, iOS and Android continue using stereo. Physical HDR, Mac-to-Windows and Windows-to-Mac high-refresh sessions, sustained presentation, stage p95 and power remain unmeasured. The 8K and higher-rate physical experiments remain open.
- Revert the RWP-90 implementation and its validation commit to restore the previous presentation and preset selection. The optional scenario identifier is ignored by earlier readers. Existing numeric picture and chroma preferences remain readable. No release, permission change, account access or production connection is part of this run.


## Windows viewer

The ordinary Windows viewer exposes Clear Office (办公细字), High Refresh (快速运动) and Design Gradient (设计渐变) in its quality menu. The fixed numerical options remain available. Clear Office requests up to 2560 pixels, 30 fps and 12 Mbps. High Refresh targets up to 2560 pixels, 120 fps and 30 Mbps, reducing the long edge to 1920 when the usable path tops out at 60 fps or below. Design Gradient requests up to 3840 pixels, 60 fps and 60 Mbps. The decoder budget, local display refresh, peer Hello flags and optional host encode ceiling constrain these requests. The current native decoder budget is 60 fps. Design Gradient offers HEVC Main10 PQ only after the local probe and the host profile agree. The Windows viewer decodes to 4:2:0 and tone maps PQ to SDR for presentation.

The menu lists the last decoded picture, including its codec and color path, alongside the host's encoder frame-rate cap and bitrate target. The local refresh line comes from the window's current display mode. The audio line follows the playback-ready layout and shows a transition while audio is switching. Selecting a video scenario leaves the independent cursor and remote audio controls alone.

The local device record retains a confirmed professional preference across reconnects. Rejection or disconnection before confirmation keeps the previous preference. Older devices with live quality controls receive compatible numeric settings. The preset identifier is sent when both endpoints have negotiated the existing capability. Sessions without live quality controls show the media feedback with quality changes disabled.

The window updates its reconnect preference on confirmation. It persists a named preset only for the verified device. Reopening a saved connection sends the numeric settings immediately if required by the host, then supplies the preset identifier after both ends negotiate that capability. Choosing a scenario on another monitor reads the current display refresh budget. A failed display switch retains the last confirmed stream settings.

## Windows system-audio surround

Windows-to-Windows system audio can use stereo, 5.1 with rear surrounds or 7.1. The viewer reads its default WASAPI render endpoint's shared mix layout when the listener enables remote sound. The host verifies the same exact speaker mask on its loopback endpoint and only confirms a layout after the stream opens. Both endpoints need matching supported layouts for surround. The legacy 48 kHz stereo path serves older peers, differing layouts, unknown masks and endpoints that refuse the surround format. A render failure during a surround subscription or a host notification that its active endpoint lost the layout can request stereo with a fresh epoch. The next manual enable or reconnection queries the current endpoint again.

| Format | WAVE speaker mask | Interleaved PCM order |
| --- | --- | --- |
| Stereo | `0x0003` | FL, FR |
| 5.1 | `0x003f` | FL, FR, FC, LFE, BL, BR |
| 7.1 | `0x063f` | FL, FR, FC, LFE, BL, BR, SL, SR |

Capability 23 gates the optional `speakerMask` offer and confirmation on audio control message 38. The host can request stereo recovery with `retryStereoEpoch` on a disabled status matching the currently accepted surround epoch. Audio frame message 39 and DTLS record kind 9 retain their existing bounds. Surround uses version 2 of the audio frame header, with channel count 6 or 8 and RFC 7845 mapping-family-1 Opus multistream payloads. An active epoch binds the frame to the selected mask. Stereo and separately authorized push-to-talk use the version 1 frame. Packet duration, loss-recovery window, queue limits and recording authorization are shared with the existing paths. Windows recordings include the family-1 Opus track mapping for surround.

- The session fixture `system_surround_restarts_stereo_on_device_loss_and_old_peers_stay_stereo` uses software endpoints over the normal Rust host/viewer session handlers. It covers both surround layouts, loss at either endpoint, a new stereo epoch, withdrawal and sessions with older peer capabilities. A second fixture restores the viewer’s audio preference before the capability reply and verifies that a late stereo status cannot replace the new surround subscription.
- The WASAPI fixtures `wasapi_virtual_surround_roundtrip_pause_resume` and `wasapi_virtual_stereo_roundtrip_pause_resume` require an isolated Wine prefix or test Windows machine with a software-only render endpoint. They exercise the production capture and playback workers and check the expected speaker mask and frequency of each channel before and after pause. The x64 test executable passed all three layouts in isolated Wine/QEMU containers with PulseAudio null sinks, no sound devices and no network. The test process requires `QUIETDESK_ISOLATED_AUDIO_CHECK=1`. For surround, set `QUIETDESK_ISOLATED_AUDIO_LAYOUT=51` or `71`.
- `scripts/run-windows-recording-checks.sh` writes fixtures through the Windows recorder and uses FFprobe and FFmpeg to check the Opus channel layout and each decoded speaker marker independently.
- Revert the Windows surround implementation commit to restore system audio to stereo. The feature adds no persisted settings. Physical Windows devices and cross-network audio latency remain unmeasured.
