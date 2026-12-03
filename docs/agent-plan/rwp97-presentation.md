# RWP-97 presentation coverage

## Native workflow

On the macOS host, open **Local Sharing**, choose **Start presentation** and
select a display. Participants use the host's connection details in their
regular connection entry. The host confirms each authenticated arrival. The
participant list shows per-connection identities and raised hands. The host
can remove a participant or end the presentation. Compatible macOS viewers
can raise or lower a hand and leave from the session toolbar.

| Capability | Implemented scope |
| --- | --- |
| Presentation video | Up to four native desktop connections, pinned to the host's selected display. Regular desktop sharing retains its three-connection limit. |
| Speech and reverse sharing | Separate, per-participant consent through macOS push-to-talk and RWP-71 reverse sharing. Speech is between the host and the corresponding participant. Reverse sharing opens in a host-only window and pauses outgoing presentation video while that window is visible. |
| Annotations and captions | Existing permission-scoped annotations and participant pointer labels/captions. |
| Meeting camera, live transcription, app-only stage and audio mixing | No coverage in this mode. |
| TV and ChromeOS | Separate one-viewer browser access subject to [RWP-92 coverage](rwp92-viewer-coverage.md). It has a local Stop action. Native presentation membership, native TV apps and wireless casting remain outside that route. |

Every presentation viewer has an independent encrypted connection. The
capture pool can share the display source while each connection owns its
encoding/transport and permissions. A relay can forward the encrypted
connection without adding a participant media mixer. The host still sends
each stream separately, so uplink and encoding scale with the viewer count.
The four-seat limit is the product limit verified on loopback. Larger rooms
and WAN performance require separately measured capacity and an evaluated
end-to-end encrypted forwarding design.

## Repeatable isolated acceptance

Run `QUIETDESK_CHECK_BUILD_DIR="$PWD/work/rwp97/swift" bash scripts/run-mac-collaboration-checks.sh`.
Run `python3 scripts/check-wire-registry.py` for the negotiated wire numbers.

On macOS 26.5.2 arm64, one run delivered its first frame to four local
receivers in 26 ms and the next frame to the three unblocked receivers in
20 ms. These observations include the fixture's polling interval. The
standalone session-tool checks passed all 14 cases.

The ad-hoc-signed fixture uses bundle ID `test.quietdesk.rwp34`, localhost
TLS, VideoToolbox-generated H.264, and an in-memory Opus source and output
sink. It exercises four viewers on one listener, a rejected fifth viewer,
a blocked receive callback with the other three still receiving, decoded
pixels, authenticated hand updates, stale room and participant IDs,
and connection removal and host stop. The audio test submits captured,
authorized synthetic Opus packets after withdrawing permission and checks
that the output count stays unchanged. The existing RWP-71 fixture also
replays reverse-share frames after withdrawal and verifies the output count.

These checks exercise production transport and native collaboration models
with synthetic sources. They do not operate the shipped desktop UI, physical
displays, live media permissions, a real TV remote, or production networks.
They count frames delivered after the tested revocation and attempt further
sends against the retired session. The fixture does not measure display-to-
display latency or previously displayed pixels.

To roll back operationally, end the presentation. Ordinary sharing and
browser access remain available through their existing entries.
