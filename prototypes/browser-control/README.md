# Browser control test fixture

This loopback fixture sends synthetic H.264 video and one host-approved click over a WebRTC session. It runs a separate TURN server and uses temporary credentials.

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

## Dependencies

Pion WebRTC v4.2.29, Pion TURN v5.1.3 and Pion DTLS v3.1.16 are pinned Go modules, each MIT. The browser provides the end-to-end stack and decoder. Playwright 1.61.1 (Apache-2.0) and FFmpeg/libx264 are test-only tools. Run the fixture against Chrome and WebKit after Pion updates, retain dependency notices for any redistributable build, and review the dependency tree and H.264 distribution/licensing terms before product adoption. Maintaining WebRTC and TURN brings ongoing upstream security updates, browser regression testing, relay capacity and abuse controls. This fixture ships neither browser binaries nor an encoder distribution. [Pion WebRTC license](https://github.com/pion/webrtc/blob/v4.2.29/LICENSE) · [Pion TURN license](https://github.com/pion/turn/blob/v5.1.3/LICENSE) · [Pion DTLS license](https://github.com/pion/dtls/blob/v3.1.16/LICENSE) · [Playwright license](https://github.com/microsoft/playwright/blob/v1.61.1/LICENSE) · [FFmpeg licensing](https://ffmpeg.org/legal.html)
