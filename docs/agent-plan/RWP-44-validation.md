# RWP-44 AV1 interoperability

The host offers the optional `av1VideoV1` Hello field after its capture adapter produces an opening AV1 keyframe with a sequence header. Viewers request `av1` only where the host offered it and the local decoder produced a picture from the synthetic probe. Missing capability fields preserve the existing HEVC/H.264 choices. Failure after selecting AV1 requests H.264 for that connection, and a new connection probes again. Android and iOS also avoid or leave AV1 at severe thermal pressure. Windows and Android senders fall back to an H.264 recovery picture when their AV1 encoder can no longer deliver.

The video packet sets bit 14 of the SPS length field for AV1. Its SPS slot carries the sized sequence-header OBU on a shown keyframe, its PPS field is zero, and the payload carries the sized low-overhead picture OBUs. Both cores check the keyframe marker against the frame header. A recovery frame carries the sequence header again when the transport or codec epoch changes. Previous builds reject the reserved length bit if accidentally routed an AV1 packet. The supported streaming format is single-layer Main, 8-bit 4:2:0. Apple constructs the `av1C` record from the sequence header for VideoToolbox.

| Platform | Send | Receive |
| --- | --- | --- |
| Windows | D3D11 Media Foundation encoder with a successful synthetic opening picture | Media Foundation transform with a successful NV12 opening picture |
| Android | MediaCodec surface encoder with a successful synthetic surface picture | MediaCodec surface decoder with a successful opening picture |
| macOS | Existing H.264/HEVC VideoToolbox encoders | Hardware VideoToolbox when an AV1 probe produces a picture |
| iOS/iPadOS | Viewer role | Hardware VideoToolbox when an AV1 probe produces a picture |

Windows and Android use their existing native codec stacks. Android retains the selected MediaCodec component's existing hardware/software behavior. Apple hardware decoding is required. FFmpeg with SVT-AV1 and dav1d is used only for offline validation.

## Reproducing the probe fixture

Android and Windows share `android/app/src/main/res/raw/viewer_av1_probe.obu`. The first four-frame sample starts at an independently decodable keyframe. Extract the first temporal unit from the IVF payload after its 32-byte file and 12-byte frame headers, using its little-endian frame length.

```sh
ffmpeg -f lavfi -i testsrc2=size=128x128:rate=30 -frames:v 4 \
  -c:v libsvtav1 -preset 10 -svtav1-params lp=2:pred-struct=1 \
  -g 2 -pix_fmt yuv420p -f ivf sample.ivf
```

The Apple probe uses a 128 × 128 solid gray frame with the same encoder settings. It contains no captured display data.

## Acceptance evidence

Rust and Swift exchanged four synthetic AV1 frames in both directions across two keyframes. The runtimes agreed on packet bytes, dependency markers and 128 × 128 format dimensions. dav1d decoded the four intact frames and rejected a damaged opening picture with the OBU envelope preserved. The Rust viewer test feeds that damage through the production wire path and verifies H.264 renegotiation, continued quality changes, and renewed AV1 negotiation on reconnect. Capability fixtures cover older hosts and viewers without a decoder.

The local Mac has an M2 Pro and its VideoToolbox AV1 hardware probe returned false. Physical Windows AV1 encoder/decoder combinations, an AV1-capable Mac, Android MediaProjection and Android/iOS thermal behavior still require device acceptance. In the event of a product rollback, reverting this feature commit restores the previous capability set and codec selection without changing stored configuration.

## Offline quality sample

Three-second 640 × 360, 30 fps clips used two logical encoding workers, a 60-frame GOP, SVT-AV1 preset 9 with low-delay prediction, and x264 veryfast with zerolatency. The raw video packet sizes exclude container overhead. Each row compares the closest tested SSIM points for that clip.

| Clip | AV1 SSIM / payload kbps / CPU time | H.264 SSIM / payload kbps / CPU time |
| --- | --- | --- |
| Static text | 0.999083 / 96.12 / 0.69 s | 0.999017 / 216.16 / 0.24 s |
| Synthetic motion | 0.970181 / 1694.09 / 0.95 s | 0.970190 / 824.31 / 0.27 s |

CPU time includes user and kernel time for the software encode command. Energy remains unmeasured. The local hardware AV1 probe is negative, and the local power monitor requires elevated access. The results describe the tested software encoders and clips. Windows GPU and mobile codec quality and energy remain open.

The wire format follows the [AV1 specification](https://aomediacodec.github.io/av1-spec/) and the [AV1 ISO Media File Format binding](https://aomediacodec.github.io/av1-isobmff/).
