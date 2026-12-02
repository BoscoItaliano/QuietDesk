# RWP-60 macOS browser pairing

QuietDesk’s **本机共享 → 浏览器接入** creates an opt-in, five-minute browser session. The Mac owner creates an invitation, pairs a tab, approves viewing, and can authorize one left click at a time. QuietDesk shares the main display using ScreenCaptureKit and VideoToolbox H.264. It excludes its own windows and ends the browser session when the owner leaves the sharing view, starts a native session, or switches away from the macOS login session. RWP-61 owns the full browser controls.

## Controller and signaling

Serve [the static controller](../../tailnet/internal/browserhost/controller/) from an independently trusted, dedicated HTTPS origin. Distribute it with the verified QuietDesk source or from infrastructure where the account and signaling operators cannot change the assets, HTTPS configuration, or deployment. The person pairing must verify this origin before loading a QR URL or pasting an invitation. Code delivered by a party trusted to run JavaScript on the controller origin can read the invitation and endpoints’ plaintext. Keep third-party scripts, workers and account login pages off this origin. For HTTPS deployment, use the response policy in [controller.go](../../tailnet/internal/browserhost/controller.go), and restrict `connect-src` to the intended signaling origin when known.

For a remote browser, configure a distinct HTTPS signaling proxy and forward its `OPTIONS` and `POST /offer/*` requests to the Mac helper’s fixed loopback port through your private forwarding setup. Keep the incoming `Origin` header and the helper’s CORS and cache headers. The helper binds only to IPv4 loopback. It accepts one authenticated offer, caps concurrent HTTP connections at eight and limits the body to 64 KiB, with header, body and negotiation timeouts. The proxy can suppress traffic or see SDP, IP/TURN candidates, ICE credentials, invitation route and metadata. The ticket secret only travels directly from the host to the browser. Network operators should provision separate, short-lived TURN allocation credentials for the Mac and browser and configure allocation limits on the TURN service. When TURN is configured at both endpoints, both use relay-only ICE. TURN carries encrypted DTLS/SCTP and DTLS-SRTP and can see packet headers and traffic timing. The existing native relay and account APIs serve their existing callers. This slice supports an operator-provisioned HTTPS proxy and TURN, with account login, discovery and TURN issuance outside this entry point.

On one Mac, start the shipped helper with `--browser-controller 9876`, enter `http://127.0.0.1:9876` as the controller origin and leave the signaling proxy unset. Open the controller in the same Mac’s browser. For the QR path, use the URL from the host’s QR. For manual pairing, transfer the host’s invitation through a private channel into the trusted controller, then compare all 64 hex digits in both interfaces. Use the existing screen-capture and accessibility permissions only as needed. Approval for viewing and each click occurs in the native window. A click is discarded while QuietDesk is the foreground app.

## Identity and lifecycle

| Material | Owner and lifetime |
| --- | --- |
| Host identity | The macOS user’s helper generates an ECDSA P-256 key in its application-support `BrowserHost/host-identity` file with mode 0600. The same public-key fingerprint appears in the QR, the native view and the manual flow across restarts. This dedicated file is separate from the macOS Keychain and native QuietDesk identity. |
| Invitation | The Mac generates a random route and an independently random one-use ticket when the owner clicks to create an invitation. The browser loads the QR ticket from the URL fragment and clears the fragment from history immediately. Manual invitations contain the same fields. The ticket is used for a Web Crypto HMAC-SHA-256 over the version, exact controller origin, signaling URL, route, expiration and SHA-256 digest of the browser’s full SDP offer. The helper spends it atomically on the first authentic offer. Reloading, failure or revocation requires a fresh invitation. |
| Certificates | The Mac and browser generate independent in-memory ECDSA P-256 DTLS keys for each session. The Mac signs the binding and entire SDP answer with its stable host identity. The browser hashes the returned SPKI, compares it to the independently pinned host fingerprint, and verifies the signature before passing the answer to WebRTC. Each native WebRTC stack checks the peer’s actual DTLS certificate against its corresponding authenticated SDP fingerprint. The offered browser certificate identifies the temporary browser device. The Mac uses the invitation deadline for its certificate and requests the remaining invitation lifetime for the browser certificate. Both applications also enforce session expiry. |
| Viewing and input | The helper authorizes viewing only after the browser’s authenticated data channel opens and the Mac owner approves. Each local click approval creates a distinct grant consumed on a valid click or cleared on revocation and end. An old click cannot consume a new grant. Browser stop, tab close, refresh, host stop and deadline close the session. Abrupt tab/transport loss is detected by channel or WebRTC state, with the five-minute deadline as the upper bound. |

The browser keeps identity and authorization in the current page’s memory. A new tab, refreshed tab, or changed host identity requires a fresh QR or fingerprint check. To reset the host identity deliberately, end the browser session and quit QuietDesk, then remove only the dedicated `BrowserHost/host-identity` file. The next invitation generates a new fingerprint and requires re-verification. Ending the session revokes its permissions immediately at the Mac. The helper expires the route and closes the peer on its own deadline. To roll back, leave the browser invitation unused or stop the session and remove the optional signaling and controller deployments.

The Go standard library and Web Crypto implement the signature, hash and HMAC. Pion and the browser’s WebRTC implementation derive the DTLS and SRTP keys. Dependencies are pinned to the RWP-59 Pion baseline and notices are included in the app. [W3C WebRTC certificate lifecycle](https://www.w3.org/TR/webrtc/#sec.cert-mgmt)

## Reproduce

```bash
mkdir -p work/rwp60/npm
npm install --prefix work/rwp60/npm --no-audit --no-fund playwright@1.61.1
export PLAYWRIGHT_BROWSERS_PATH="$PWD/work/rwp60/browsers"
work/rwp60/npm/node_modules/.bin/playwright install webkit
./scripts/run-browser-host-checks.sh
GOFLAGS=-p=2 go -C tailnet test -race -mod=readonly ./internal/browserhost
```

The browser test runs the same Swift host session, the shipped Go helper, and QuietDesk's VideoToolbox encoder with synthetic pixels and a recording click sink. It serves the real controller on a separate origin and passes SDP through a separate loopback HTTP proxy. It starts only the TURN mode of the RWP-59 process. It exercises decoded video, AEAD SRTP, both relay candidates, verification failure for replaced answers and fingerprints, wrong Origin, altered offers, replay, click consent, revocation, logout, refresh, and stable identity with new DTLS certificates. The Go tests exercise invitation expiry and rejection and recovery at connection capacity. No physical displays or macOS input are touched by the automation.

Public egress from two networks, operator HTTPS deployment, actual Safari and mobile browsers, the QR camera scan, physical capture and input remain outside this isolated run.
