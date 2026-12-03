# RWP-66 Swift concurrency and capture lifecycle

## Scope

This work starts at `8822dfe9`, which includes `fa500ec2`. It retains Swift 5 language mode and enables StrictConcurrency for the `QuietDeskCore` target in ordinary SwiftPM builds. The diagnostic run explicitly enables complete checking for the macOS app, core, update tool and package check runner. The project keeps macOS 14 and iOS 17 as its declared minimums.

- The media queue owns display reconfiguration completions. It removes each completion before invoking it and drains outstanding completions on stop. The stop request retains the media session until cleanup runs. The datagram send closures capture finalized packet values.
- The root host owns screen notifications and forwards a coalesced update to its current inbound sessions. A display switch rechecks its session, peer and streamer after shareable content returns. Both display inventory paths use the existing cancellable callback adapter.
- Capture constructs the fallback screenshot configuration on the capture queue and accepts its result only for the current cursor request and stream. Cancelling the display-switch screenshot wait discards the eventual result. The audio sample callback checks the stream identity against the active delivery stream under the existing lock.
- The check runner's counters use its existing synchronized box. This resolves a fixture build error independently of product changes.

## Evidence

The validation host ran Apple Swift 6.3.3 with the macOS 26.5 SDK on macOS 26.5.2 on Apple silicon, targeting macOS 14. Compiler invocations used up to two jobs. The baseline command was `swift build --jobs 2 -Xswiftc -strict-concurrency=complete` with an isolated scratch path. Count each distinct file, location and diagnostic once.

| Area | Baseline | Candidate |
| --- | ---: | ---: |
| `MediaSession.swift` complete diagnostics | 17 warnings | 11 warnings |
| `Capture.swift` complete diagnostics | 10 warnings | 6 warnings |
| Package check runner | 2 errors at the top-level counters | Complete build passes |

The original full-package build stopped after the check-runner errors. The per-file counts come from compilation of the named files. Standalone `AppChecks` have their own logs and diagnostics.

The targeted media regression fails with the baseline core because releasing the owner can skip its stop callback. The test passes on the candidate. Each side supplies its own preparation callback, and the surviving session stays suspended until its own callback completes. The baseline comparison linked cached RWP-65 objects with unchanged `QuietDeskCore` source through `8822dfe9`. Logs are under the task workspace’s `work/rwp66/`. The baseline diagnostics, final arm64 build, targeted core rebuild and regression timings are in `baseline.log`, `arm-final-product.log`, `core-after.log` and `media-suspension-timing.log`.

The synthetic host-session check removes one of two displays, revokes the closing window's input and delivers a queued update after teardown. Both host sessions use fixture permissions and loopback-only peer objects. Additional checks cover a held capture startup, delayed ScreenCaptureKit substitute callbacks, release of injected pressed keys and regrant of input. The clipboard fixture uses dedicated pasteboard names. These checks do not launch the production app or access physical screens, camera, microphone or input.

The arm64 package build completed under complete diagnostics. The isolated checks passed with 18 display cases, 11 connection-recovery cases, 8 connection-startup cases, 9 capture-lifecycle cases, 3 host-session cases, 3 multi-session cases, 55 video-pipeline cases, 13 video-sample cases, 83 app cases and both targeted media-stop cases. The TCP media fixture constrained the listener to loopback, disabled host UDP in a local fixture copy, and verified that a stalled decoder recovered while its old reply was discarded.

A CPU-side microbenchmark used an immediate mock capture preparation and timed 5,000 media configuration suspensions after 100 warm-ups in each of five alternating baseline and candidate runs. Medians of the five run percentiles were 10.67 µs versus 11.17 µs (p50) and 28.13 µs versus 29.83 µs (p95). This measures dispatch, completion bookkeeping and semaphore wake-up. Real display-switch latency, video throughput and frame pacing require live capture measurements.

## Universal packaging

The ordinary release build and packaging scripts produced a local ad hoc signed macOS 0.7.3 build 25 from `46a92866`. The app executable and both embedded helpers contain arm64 and x86_64 slices. The app executable declares macOS 14.0 on both. The bundle and extracted app ZIP passed deep, strict signature checks on both slices. The DMG passed `hdiutil verify`, all three package hashes matched, and the source ZIP matched its 1,596 tracked inputs byte-for-byte. This report was added after packaging. See `universal-build.log`, `package.log` and `package-verification.log` in the task workspace. Installation, notarization and an Intel hardware run remain untested.

## Remaining review and rollback

Review the ScreenCaptureKit object handoffs, the VideoToolbox encoder cleanup queue, legacy Peer callback crossings, and the callback adapter's transfer of framework results before switching any target to Swift 6 mode. ScreenCaptureKit filter and configuration mutations still await system replies. Prompt cancellation of a read-only wait does not cancel the underlying system request. Review real multi-monitor hotplug, system permission withdrawal, audio reattachment, and Intel runtime behavior on dedicated hardware.

This card changes capture and session ownership. AV1 negotiation and Linux platform adaptation remain under RWP-44 and RWP-57. The implementation branch is for parent acceptance and local integration. Revert the affected functional commit to roll back each product change. Reverting the separate package settings commit removes the default core diagnostic opt-in.
