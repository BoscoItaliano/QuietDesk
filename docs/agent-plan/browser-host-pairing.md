# macOS browser pairing and control

QuietDesk’s **本机共享 → 浏览器接入** creates an opt-in, five-minute browser session. The Mac owner creates an invitation and approves viewing for the paired tab. The owner can approve one left click or explicitly grant a viewer’s request for continuous keyboard and mouse control for that session. QuietDesk starts on the main display using ScreenCaptureKit and VideoToolbox H.264. It excludes its own windows and ends the browser session when the owner leaves the sharing view, starts a native session, or switches away from the macOS login session.

## Controller and account access

Serve [the static controller](../../tailnet/internal/browserhost/controller/) from an independently trusted, dedicated HTTPS origin. Distribute it with the verified QuietDesk source or from infrastructure where the account and signaling operators cannot change the assets, HTTPS configuration, or deployment. The person pairing must verify this origin before loading a QR URL or pasting an invitation. Code delivered by a party trusted to run JavaScript on the controller origin can read the invitation and endpoints’ plaintext. Keep third-party scripts, workers and account login pages off this origin. For HTTPS deployment, use the response policy in [controller.go](../../tailnet/internal/browserhost/controller.go), and restrict `connect-src` to the intended signaling origin when known.

With QuietDesk signed in, enable **通过账户服务转发信令** on the Mac, enter the independently trusted controller origin, and create an invitation. In the account web console at **浏览器接入** (`/me/browser`), sign in as the host device’s account. The directory lists that account’s devices with an active browser invitation and links to the independently administered controller. Verify the controller origin against the Mac before using the link. Register a temporary browser device for the selected target and copy its one-use account ticket. Scan the Mac’s QR or transfer its invitation privately to the verified controller, and paste the account ticket into the controller. Compare the first fingerprint with the Mac, then pair. The Mac must still approve viewing for each session.

The Mac uses the existing signed account API over an outbound connection. The directory leases one rendezvous per opted-in native device for up to five minutes. The account ticket is hashed at rest and scoped to the issuing web login, target route and exact controller origin. Each route holds one bounded offer and one bounded answer, each delivered once. The account service can see SDP, routes, IP and TURN candidates, ICE credentials and timing. The invitation secret stays with the host and controller, and authenticates the complete browser offer. The browser verifies the signed answer against the host fingerprint before using it. Web logout, directory revocation, native device revocation, the native helper stopping and expiry close the route or cause its lease to lapse. The account page displays the device’s reported fingerprint for identification. Confirm identity against the Mac itself.

The account origin and independently administered HTTPS controller origin must differ. A deployment may instead forward `OPTIONS` and `POST /offer/*` from a separate HTTPS proxy to the Mac helper’s fixed loopback port through a private forwarding setup. Preserve the incoming `Origin` and the helper’s CORS and cache headers. This direct path keeps its eight-connection cap, 64 KiB body limit and negotiation timeouts. The account path needs no HTTP port on the Mac.

For networks where direct ICE does not connect, provision endpoint-specific, short-lived TURN allocation credentials and configure limits on the TURN service. Both endpoints use relay-only ICE when TURN is configured on both. TURN forwards encrypted DTLS/SCTP and DTLS-SRTP and sees packet headers and timing. Native relay and account clients retain their existing routes.

On one Mac, start the shipped helper with `--browser-controller 9876`, enter `http://127.0.0.1:9876` as the controller origin and leave the signaling proxy unset. Open the controller in the same Mac’s browser. For the QR path, use the URL from the host’s QR. For manual pairing, transfer the host’s invitation through a private channel into the trusted controller, then compare all 64 hex digits in both interfaces. Use the existing screen-capture and accessibility permissions only as needed. Approve viewing, one click, or a request for continuous keyboard and mouse control in the native window. A click is discarded while QuietDesk is the foreground app.

## During a session

The controller shows the verified target after pairing and shows when the first H.264 frame has decoded. Use **Screen zoom** to fit the shared display or enlarge it to 150% or 200%. Pointer positions remain relative to the displayed image at each zoom level. **Enter full screen** appears when the browser supports full screen for the shared display.

After the Mac approves viewing, focus the shared screen once the Mac has also approved **Request keyboard and mouse**. The controller sends normal physical key presses, mouse clicks and drag, and wheel scroll. The host’s active keyboard layout interprets physical keys. Browser composition text stays local. F5, F11 and Command or Ctrl with L, N, R, T or W stay with the browser. Escape or Tab leaves screen focus, and focus loss or a tab switch releases held keys and buttons. The Mac can revoke keyboard and mouse control. The viewer can switch to viewing only or end the session at any time. A new grant requires another explicit approval. A Mac with the earlier web implementation can still approve a single click.

### In-session collaboration

The Mac can allow or revoke chat, clipboard text, file transfer, display selection and system sound individually as the endpoints negotiate support. The browser receives these controls after the Mac approves viewing. A new session requires new approvals. The Mac checks the current approval before applying messages delivered by the helper.

- **Chat** keeps the latest 20 messages in the current session. Each message is limited to 1 KiB of UTF-8 text.
- **Clipboard text** is limited to 4 KiB. **Read clipboard into draft** and **Copy received text** invoke the local clipboard only on a click. Reading leaves an editable draft that the user can inspect before sending. Paste into the draft or select received text to copy manually if browser clipboard access is unavailable or denied.
- **File transfer** offers one file at a time, with independent source and save selection. The receiver approves the save location before transfer. Each chunk is at most 12 KiB and the receiver acknowledges it after writing. The receiver commits the destination after all bytes arrive. Canceling an unfinished transfer discards temporary data. The browser interrupts unfinished transfers when the tab is hidden or when it receives a screen orientation change. Files may be at most 1 GiB and transfers must finish within the session lifetime. Sending from a browser uses its file input. Saving to the browser requires its streaming save picker. [Chrome File System Access API](https://developer.chrome.com/docs/capabilities/web-apis/file-system-access)
- **Shared display** offers the capturable displays when more than one is available. Selecting another display releases held inputs and requires new keyboard and mouse approval.
- **System sound** uses the negotiated Opus track and ScreenCaptureKit audio when the Mac explicitly starts system sound sharing. The browser requires **Play shared sound**. Muting or hiding the tab stops local playback. The Mac can revoke permission at any time.

## Identity and lifecycle

| Material | Owner and lifetime |
| --- | --- |
| Host identity | The macOS user’s helper generates an ECDSA P-256 key in its application-support `BrowserHost/host-identity` file with mode 0600. The same public-key fingerprint appears in the QR, the native view and the manual flow across restarts. This dedicated file is separate from the macOS Keychain and native QuietDesk identity. |
| Invitation | The Mac generates a random route and an independently random one-use ticket when the owner clicks to create an invitation. The browser loads the QR ticket from the URL fragment and clears the fragment from history immediately. Manual invitations contain the same fields. The ticket is used for a Web Crypto HMAC-SHA-256 over the version, exact controller origin, signaling URL, route, expiration and SHA-256 digest of the browser’s full SDP offer. The helper spends it atomically on the first authentic offer. Reloading, failure or revocation requires a fresh invitation. |
| Certificates | The Mac and browser generate independent in-memory ECDSA P-256 DTLS keys for each session. The Mac signs the binding and entire SDP answer with its stable host identity. The browser hashes the returned SPKI, compares it to the independently pinned host fingerprint, and verifies the signature before passing the answer to WebRTC. Each native WebRTC stack checks the peer’s actual DTLS certificate against its corresponding authenticated SDP fingerprint. The offered browser certificate identifies the temporary browser device. The Mac uses the invitation deadline for its certificate and requests the remaining invitation lifetime for the browser certificate. Both applications also enforce session expiry. |
| Viewing and input | The helper authorizes viewing only after the browser’s authenticated data channel opens and the Mac owner approves. Each click approval creates a distinct one-use grant. Continuous input uses a separate grant issued by the local Mac after an explicit request. Revocation clears the native grant before any queued input can reach the injector. The controller and helper bound input backlogs, and the native path releases held keys and buttons on loss of the grant or the session. Browser stop, tab close, refresh, host stop and deadline close the session. Abrupt tab/transport loss is detected by channel or WebRTC state, with the five-minute deadline as the upper bound. |

Select **Save this verified host on this controller** during a verified pairing to retain its fingerprint in this controller origin’s browser storage. Later invitations for the same account server and native device ID reuse the saved fingerprint. Changing the key requires a fresh verification and explicit save. The **Saved hosts** list can forget the saved fingerprint. Forgetting only affects future pairings. Invitations, account tickets, DTLS keys and viewing/control approval expire with each session. Refreshing a tab requires a new invitation and, for the account flow, a new account ticket. To reset the host identity deliberately, end the browser session and quit QuietDesk, then remove only the dedicated `BrowserHost/host-identity` file. The next invitation generates a new fingerprint and requires re-verification. Ending the session revokes its permissions immediately at the Mac. The helper expires the route and closes the peer on its own deadline. To roll back, leave the browser invitation unused or stop the session and remove the optional signaling and controller deployments. Account rollback can leave migration 020 in place for a compatible service or restore a pre-migration database backup when rolling back the server binary.

The Go standard library and Web Crypto implement the signature, hash and HMAC. Pion and the browser’s WebRTC implementation derive the DTLS and SRTP keys. Dependencies are pinned to the RWP-59 Pion baseline and notices are included in the app. [W3C WebRTC certificate lifecycle](https://www.w3.org/TR/webrtc/#sec.cert-mgmt)

## Reproduce

```bash
mkdir -p work/rwp60/npm
npm install --prefix work/rwp60/npm --no-audit --no-fund playwright@1.61.1
export PLAYWRIGHT_BROWSERS_PATH="$PWD/work/rwp60/browsers"
work/rwp60/npm/node_modules/.bin/playwright install chromium webkit firefox
./scripts/run-browser-host-checks.sh
GOFLAGS=-p=2 go -C tailnet test -race -mod=readonly ./internal/browserhost
```

The browser test runs the same Swift host session, the shipped Go helper, and QuietDesk's VideoToolbox encoder with synthetic pixels and a recording click sink. It serves the real controller on a separate origin and passes SDP through a separate loopback HTTP proxy. It starts only the TURN mode of the RWP-59 process. It exercises decoded video, AEAD SRTP, both relay candidates, verification failure for replaced answers and fingerprints, wrong Origin, altered offers, replay, click consent, revocation, logout, refresh, and stable identity with new DTLS certificates. The Go tests exercise invitation expiry and rejection and recovery at connection capacity. No physical displays or macOS input are touched by the automation.

The account-path test runs the production account handlers, SQLite migrations and signed account kernel with synthetic credentials, on a separate loopback origin from the embedded controller. It checks directory-issued tickets, one-time account signaling, decoded H.264 after consent, refresh and logout, saved identity reuse and host key rotation. The account test also requests and cancels control, grants continuous input, checks zoomed coordinates, records mouse drag, wheel and key events through the native input injector, and checks releases on tab switch, revocation and account logout. Browser/server signaling is confined to negotiation, and media and input travel on the existing authenticated WebRTC peer.

Public egress from two networks, operator HTTPS deployment, actual Safari and mobile browsers, the QR camera scan, physical capture, macOS input permissions and physical input remain outside the isolated run.

On upgrade from 020, pending routes expire once because their original owner was not stored. Host identity keys and saved browser trust are unaffected. Migration 021 retires any pending browser registration when a host switches owners or its device or account is deactivated. A new owner must explicitly open a new host session. Previously issued browser tickets cannot be used to continue the retired route.

Run the account path separately for additional browser engines after building the fixtures above.

```bash
RWP61_BROWSER=webkit RWP60_CHECK_ROOT="$PWD/work/rwp60" GOFLAGS=-p=2 \
  go -C server test -mod=readonly ./internal/server -run '^TestBrowserHostNativeFlow$' -count=1 -timeout=2m -v
```

The same command accepts `chrome`, `software` (Chrome launched with accelerated video decode disabled), and `firefox`.

## Browser acceptance

The following results apply to macOS 26.5.2 (25F84) on Apple silicon, with a loopback TLS account service, the Swift host session and Go helper, a TURN relay, synthetic captured pixels, and an input injector pointed at a recording sink.

| Controller | Result |
| --- | --- |
| Chrome 158.0.8127.91 | H.264 first frame, saved identity and rotation warning, viewing consent, ordinary keyboard and mouse, zoomed coordinates, view-only, revocation, refresh and account logout passed. |
| Chrome 158.0.8127.91 with accelerated video decode disabled | The same account flow decoded the first H.264 frame and passed input and cleanup checks. |
| Playwright WebKit 26.5 | H.264 and the same account input and cleanup flow passed. Safari 26.5.2 itself still needs a device run. |
| Playwright Firefox 151.0 | This build advertised no WebRTC H.264. It is outside the tested viewing and control range. |

The account checks cover held-key release from the shared screen and the document visibility handler. Browser automation kept the controller tab active during attempts to switch away, so the visibility case uses a simulated background event in a real browser. OS input method composition, actual foreground tab switching, physical input and screen capture permissions, production identity, and cross-network sessions still need physical-device or deployment verification.


## RWP-62 isolated verification

The loopback fixture uses the production controller, helper, and Swift session with generated H.264 frames, a recording input sink, and temporary files. The Chrome fixture injects clipboard denial and the WebKit fixture removes the clipboard API. The tests use the manual text path in both cases and replay an expired grant to verify revocation. Browser saves use the actual streaming write API inside isolated browser storage, with the destination picker replaced by a fixture. Display options are synthetic, and the audio fixture encodes silence. The Chromium mobile viewport/orientation case uses device emulation. The background case dispatches a visibility change if the headless browser leaves the original tab visible.

Physical coverage still includes the native save panels, real system clipboard denial, system and Safari fullscreen, physical external-display switching, ScreenCaptureKit audio and its macOS permission state, and tab/background and rotation behavior on mobile hardware. The RWP-61 controller can still pair for screen viewing and the existing input approvals. To revert the RWP-62 changes, revert its feature commits in reverse order and rebuild the controller and native helper with the app.
