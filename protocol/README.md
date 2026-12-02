# Desktop wire registry

[registry.json](registry.json) owns the message and capability numbers. The
registered message payload limits exclude the four-byte big-endian frame length
and the one-byte kind. The existing frame ceiling is 16 MiB including the
kind. Many legacy handlers impose smaller limits per operation. The table
records their outer limits and preserves historically accepted framing
behavior. Message 48 is Apple-only. It retains its existing value and is
unrecognized by Rust.

`control` means TLS desktop control, either with `quietdesk-control/1` or
with the legacy no-ALPN fallback. The TLS auxiliary channels are
`quietdesk-media/1`, `quietdesk-bulk/1`, `quietdesk-mapping/1` and
`quietdesk-files/1`. Media datagrams use a separately bound DTLS path with
their own record kinds and length ceiling. Keep those record kinds distinct
from this framed message namespace. Approval, relay signaling and account
requests also have separate framing.

### Capability negotiation version 1

The host includes optional Boolean `capabilityNegotiationV1: true` in its
existing Hello. The sender omits the field when adding it would exceed the
existing 4 KiB JSON ceiling. After accepting that authenticated Hello, a supporting viewer
sends one kind 51 offer. The offer itself signals viewer support. The host
responds with one offer only after accepting the viewer's offer. The payload
is a list of big-endian unsigned 16-bit identifiers, at most 128 bytes. The
empty set is valid. Implementations ignore unknown IDs and collapse repeated
IDs within one offer. A second offer, an unsolicited offer at a viewer, an
odd-length offer or an oversized offer is a protocol error. Offers are bound
to the current authenticated control connection and are discarded with that
connection. Capture, initial stream settings, and first-frame credits proceed
without waiting for negotiation.

Capability 1, `textChat`, is the RWP-01 demonstration contract. Each side
computes the intersection of its implemented capabilities and the received offer.
Shipping endpoints currently send an empty offer. The wire fixtures opt in to
text chat to exercise its agreement and consent rules until a chat handler ships.
At use time, `permits` also requires current, separate viewer and host consent.
A host withdrawal therefore takes effect with the next check without changing
the intersection. Existing control, clipboard, and standalone file admission
keep their own gates. RWP-18 owns the chat payload, consent events, and use of
that gate by the eventual chat handler.

### Updating and checking

Add a new number to the registry and run `python3 scripts/check-wire-registry.py
--write` to regenerate the checked-in Swift and Rust bindings. Existing build
and interop scripts check these bindings without rewriting them. Preserve
every published number and rebase before assigning a candidate number. Coordinate
changes to an unpublished allocation with its downstream owners.

[Fixtures](fixtures/rwp-01/) contain frozen Swift- and Rust-encoded framed
bytes for a legacy Hello, the same Hello with an unknown field, the legacy
H.264 first frame and its acknowledgement, and a capability offer.
`vectors.json` records expected intersections, protocol error categories and
chat policy outcomes. The Swift fixture generator uses a synthetic 32×32
picture. Rust consumes it, re-encodes its decoded packet and emits its own
serialized Hello and offer, which Swift then consumes. The interop check also
runs a live, synthetic 640×360 stream in both directions over loopback TLS,
including through an opaque TCP forwarder.

Run `scripts/run-windows-interop-checks.sh --capabilities-only`. To check a
specific old Rust build, set `QUIETDESK_BASELINE_PROBE` to its absolute
executable path. The script runs it as both viewer and host.
