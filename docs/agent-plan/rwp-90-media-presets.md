# RWP-90 media presets and validation

On the macOS viewer, open the session toolbar's 画质 menu or the quality section of the session settings. The active session supplies the format capabilities. 清晰办公 prioritizes HEVC 4:4:4 with a 2560-pixel long edge and 30 fps cap. 高刷流畅 prioritizes 4:2:0 in a 2560 × 1440 / 120 fps class when available. It uses the 1920-pixel class when the session is limited to 60 fps or below. 设计渐变 targets a 3840-pixel long edge at up to 60 fps. It requests HEVC Main10 P3/PQ only when the host advertises it and the local decoder passes the existing probe. When PQ is unavailable it can use SDR 4:4:4 if both ends support it. HEVC falls back to H.264 when the usable peer path requires it.

The quality receipt shows confirmed dimensions, the codec observed on the decoded frame, stream chroma, decoded SDR or PQ, viewer SDR tone mapping when used, configured encoder frame-rate cap, target bitrate, and the local screen's reported refresh limit when available. It shows the applied audio track after an active audio status. Audio uses Opus 48 kHz stereo. The preset sends no changes to audio enablement or independent cursor selection.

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
- Remote audio status and packet validation are stereo. The Core Audio round trip distinguishes a left 440 Hz marker from a right 880 Hz marker. A 5.1 or 7.1 capture layout, per-channel wire mapping, speaker renderer and spatial capability have not been implemented or advertised. Live audio output, physical HDR, Mac-to-Windows and Windows-to-Mac high-refresh sessions, sustained presentation, stage p95 and power remain unmeasured. Windows, iOS and Android retain their existing viewer UI. The 8K and higher-rate physical experiments remain open.
- Revert the RWP-90 implementation and its validation commit to restore the previous presentation and preset selection. The optional scenario identifier is ignored by earlier readers. Existing numeric picture and chroma preferences remain readable. No release, permission change, account access or production connection is part of this run.
