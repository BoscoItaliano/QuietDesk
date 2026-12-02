# RWP-59 browser control feasibility

**Go for the isolated WebRTC path. Product no-go.** A native Go fixture can deliver H.264 and one authorized click over an AEAD-only WebRTC session without giving a TURN process the session keys. Production acceptance still requires an account-independent trust bootstrap, a supported QuietDesk host integration and two actual networks. The prototype has its own Go module and loopback listeners. It registers no QuietDesk route or user entry point.

## Boundaries and credentials

```text
Trusted fixture loopback HTTP
browser code + expected target fingerprint + short invitation <--- host fixture
browser offer / host answer (SDP)                             <--> host fixture

End-to-end session
browser <===== DTLS/SCTP (invitation, input, status) ========> native host fixture
browser <===== DTLS-SRTP (H.264) ============================ native host fixture
                   \--- TURN over TCP ---/
                  separate forwarding process

Account service stays outside these paths.
```

- **Relay credential.** The harness creates a random TURN password for each case and passes it to the relay and host processes in their environment. The browser receives it from the trusted fixture origin. The relay uses it to authorize allocations and sees addresses, timing, packet lengths and visible RTP headers. It has neither endpoint's DTLS private key nor the invitation.
- **Session credentials.** The host creates an in-memory ECDSA P-256 certificate and a host-issued random, single-use view ticket with a two-minute absolute session deadline. The fixture passes the expected SHA-256 fingerprint and invitation to the browser from the trusted host origin, independently of the answer SDP. The browser rejects a different advertised fingerprint, and its native WebRTC stack verifies the presented certificate. The browser-generated DTLS key is owned by the engine. The browser sends the ticket after DTLS opens. The host consumes the ticket before sending media and accepts at most one result-changing click after a separate host-operator grant. The page holds the test ticket in memory to exercise replay and clears it on replay or channel close. There are no native pairing keys or persistent credentials in the page.
- **Outer and inner encryption.** HTTPS/WSS authenticates a server and encrypts the browser-to-server transport. If a relay terminates WSS, it can read WebSocket payloads unless those payloads already carry an independent endpoint-to-endpoint protocol. This fixture uses no WebSocket. The TCP TURN leg carries DTLS/SCTP and DTLS-SRTP datagrams between the endpoints. The trusted bootstrap is HTTP on loopback and is suitable only for this fixture. A production bootstrap must authenticate the host fingerprint and independently establish trust in the controller origin and code. An account service that can substitute the fingerprint or modify the delivered client code sits inside the effective trust boundary.

The relay evidence counts DTLS application records and packets with RTP-like headers at the allocation's forwarding socket, and checks for an exact clear click marker. The marker check is a plaintext regression signal. The cryptographic case rests on endpoint certificate verification, the mandatory suites, the selected relay-to-relay candidate pair, and browser transport stats. The fixture configures `TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256` for DTLS and `SRTP_AEAD_AES_128_GCM` for SRTP, with no alternate suite configured. [RFC 8827](https://www.rfc-editor.org/rfc/rfc8827) · [W3C WebRTC](https://www.w3.org/TR/webrtc/)

## Current QuietDesk contracts and decision

- [Swift transport](../../Sources/QuietDeskCore/Transport.swift) and [Windows TLS](../../windows/core/src/tls.rs) use TLS 1.2 external PSK with `TLS_PSK_WITH_AES_128_GCM_SHA256`, specific PSK identity labels and disabled tickets/resumption. Browser WebSocket and WebRTC APIs do not configure external TLS PSK. This fixture speaks WebRTC, so an existing QuietDesk TLS-PSK listener cannot accept it.
- [QuietDesk Relay](../../relay/README.md) authenticates service requests and forwards TCP/UDP. Its [signed relay ticket](../../relay/ticket.go) scopes admission by role, target and expiry. Its trust and lifecycle rules are useful inputs for RWP-60. TURN is a different transport and this test uses no production relay ticket.
- [Account sessions](../../server/internal/server/session_routes.go) and [temporary assistance](../../server/internal/sessions/assist.go) distinguish device actors from guests, bind participants and expire or revoke access. Specifically, `approveAssist` generates the common native handoff password and `assistSnapshot` can decrypt the stored handoff. Reusing that password as the browser's end-to-end session secret would place account service inside the session trust boundary. The production account handoff can authorize a narrowly scoped route, while target identity and session keys need to originate at the endpoints and be authenticated independently. The local fixture models one invite, one session and explicit host control, without exercising actual account actors, native protocol frames or issuer signatures.

RWP-60–62 need a product decision on the trust root and transport. WebRTC would require binding the host's ephemeral certificate to a stable, independently verifiable host identity, an independently trusted browser origin, and a native host adapter that reuses QuietDesk's media and permission handlers. Operate TURN only after testing both network paths, abuse limits and expiry. A TLS-PSK-compatible option would require a maintained, reviewed browser-compatible TLS stack (such as a separately evaluated WASM build of OpenSSL) and a byte-forwarding carrier. That option preserves the old wire handshake but still requires resolving endpoint-only enrollment, codec and input behavior, patching, browser support and dependency review. The existing account-issued PSK does not meet the required trust boundary for either option.

## Reproduce

From the repository root on macOS with Go 1.26.4, Node.js, Chrome, and FFmpeg with libx264 installed:

```bash
mkdir -p work/rwp59/npm
npm install --prefix work/rwp59/npm --no-audit --no-fund playwright@1.61.1
PLAYWRIGHT_BROWSERS_PATH="$PWD/work/rwp59/browsers" work/rwp59/npm/node_modules/.bin/playwright install webkit
set -o pipefail
mkdir -p outputs
./prototypes/browser-control/run.sh 2>&1 | tee outputs/RWP-59-browser-checks.txt
```

The runner starts separate loopback relay and host processes for each scenario. All input is confined to the host's synthetic counter. It uses a fresh browser context and no capture, cursor lock, native input injection, or browser permissions. Ending the session stops media and clears host control and ticket state. Reusing the original offer after closure returns HTTP 410. Terminate the runner to exit, then discard `work/rwp59` after the processes exit. Only the prototype directory is tracked.

## Test matrix and known gaps

Baseline `d76b06200ef0b5f4baf927b4ecb1d562fe5ff5f0`. macOS 26.5.2 (25F84), Apple Silicon, Chrome 158.0.8127.91 and Playwright WebKit 26.5 (build 2311), using native browser H.264 playback. FFmpeg generates a synthetic 320×180 H.264 constrained-baseline level 3.1 IDR. The host sends it periodically after authentication. The browser samples the decoded center pixel from the video, and its stats confirm H.264, relay on both ends and AEAD SRTP. The browser and host use the same machine and network. The test uses a fixture-specific anonymous ticket and no production account.

| Case | Required evidence |
| --- | --- |
| View and render | Browser video reports 320×180, with a decoded red center pixel. Both TURN candidate types report relay. Relay forwards DTLS application and protected RTP-shaped datagrams. |
| Identify target | Replaced advertised fingerprint fails before connection. Replacement certificate with the original advertised fingerprint fails at DTLS. Both cases produce zero application records and zero media at the relay. |
| Ticket and consent | Wrong ticket reaches the authenticated host but enables no media. Replaying the live ticket fails. Click before local approval fails. A scripted button event sends no command, one browser click after approval increments the host counter, and a click after explicit revocation fails. |
| Active close | Browser receives an end acknowledgment, detaches the track, and the host peer closes. Original offer replay is rejected. |

All four scenarios passed in both engines with the race-enabled Go fixture. Chrome decoded center RGBA `254,0,0,255` and WebKit decoded `255,25,0,255`. A successful case yielded 32 forwarded DTLS application records per engine and 18/15 RTP-shaped packets respectively. Both identity failures yielded zero of either, and both wrong-ticket cases yielded zero RTP-shaped packets. The relay observed no clear click marker. The host ended with one accepted click per engine, and both replayed offers got HTTP 410.

The initial TURN-over-UDP trial on the same loopback setup worked in Chrome and timed out during ICE gathering in Playwright WebKit. The selected fixture uses TURN over TCP without a runtime fallback. This does not establish that WebKit fails over UDP in other setups. The tests establish WebKit-engine behavior in Playwright, with Safari and mobile devices still pending. The test covers one browser click with a focused page. Real keyboard mappings, IME, OS-reserved shortcuts, pointer capture/lock, relative motion, touch, focus loss and real host input injection all require separate acceptance. DOM events and browser permission or activation boundaries cannot guarantee OS-level control. The fixture's trusted-click filter is local UI behavior, with authorization enforced again at the host for the actual input action. [Pointer Events Level 3](https://www.w3.org/TR/pointerevents3/) · [Playwright browser coverage](https://playwright.dev/docs/browsers)

Actual second network and dual public egress, QuietDesk native host adapters, account-mediated enrollment, authenticated production controller delivery, physical input, H.264 hardware/latency coverage and release app signing/installation remain unverified. The prototype intentionally has no public listener and uses synthetic media.

## Dependencies and maintenance

Pion WebRTC v4.2.29, Pion TURN v5.1.3 and Pion DTLS v3.1.16 are pinned Go modules, each MIT. The browser provides the end-to-end stack and decoder. Playwright 1.61.1 (Apache-2.0) and FFmpeg/libx264 are test-only tools. Run the fixture against Chrome and WebKit after Pion updates, retain dependency notices for any redistributable build, and review the dependency tree and H.264 distribution/licensing terms before product adoption. Maintaining WebRTC and TURN brings ongoing upstream security updates, browser regression testing, relay capacity and abuse controls. This fixture ships neither browser binaries nor an encoder distribution. [Pion WebRTC license](https://github.com/pion/webrtc/blob/v4.2.29/LICENSE) · [Pion TURN license](https://github.com/pion/turn/blob/v5.1.3/LICENSE) · [Pion DTLS license](https://github.com/pion/dtls/blob/v3.1.16/LICENSE) · [Playwright license](https://github.com/microsoft/playwright/blob/v1.61.1/LICENSE) · [FFmpeg licensing](https://ffmpeg.org/legal.html)

The existing relay suite and account server's assist/ticket-focused tests passed:

```bash
GOFLAGS=-p=2 ./scripts/run-relay-server-checks.sh
GOFLAGS=-p=2 go -C server test -mod=readonly ./internal/server -run '^(TestAssist|TestTemporaryAssist|TestSignedSessionsAndRelayTickets)' -count=1
```

The full account interop script also covers Headscale, Swift, Windows and mobile release paths outside this fixture.
