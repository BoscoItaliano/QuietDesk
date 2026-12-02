# RWP-27 temporary assistance API

The account server exposes `POST /api/v1/assist/device` for a signed, logged-in technician and `POST /api/v1/assist/guest` for the person at the assisted machine. Check `features.temporaryAssist` in server info before offering the workflow. Both parties use the same account server over HTTPS. Loopback HTTP is available in test fixtures.

The technician uses the ordinary signed-device request headers. The guest sends a random, 32-byte base64url token in the JSON field `guestToken`. Generate one token per invitation. The server binds each token to a single invitation. A guest token cannot authenticate any account API. Neither role should log the request, the invitation code, the guest token, the relay ticket, or the transport password.

A create request contains a locally generated `invite` (standard `s_` ID) and a locally generated 16-character `assist16` code. Retain the entire create request until its result is known. Show its code only to the creator, who can share it with the other participant. Claim sends the code alone and returns the invite ID. Keep the request and the same principal for a retry after an ambiguous response. A claim binds one technician account/device or one guest token, as appropriate. Switching accounts or devices cannot transfer a claim.

## Native bridge

All calls use the existing bridge envelope with a unique `id`, an `op`, and a `params` object.

| Operation | Parameters | Result |
| --- | --- | --- |
| `assist.invitation.new` | `{}` | A complete create request with an invite ID and code |
| `assist.device.request` | The request body for any signed technician action | The API status |
| `assist.guest.open` | `{}` | `{"handle":1}` with a local handle and an in-memory token |
| `assist.guest.request` | `{"handle":1,"request":{"action":"status","invite":"…"}}` | The API status, with the bridge supplying the token |
| `assist.guest.close` | `{"handle":1}` | `{"ok":true}` after cancelling local requests and dropping the token |

A guest handle belongs to one invitation. To exit, close the local transport and send the `close` API action with the same handle before disposing of it. If the API is unreachable, close the local transport and discard credentials immediately. The server expires the invitation or session independently. A new open returns a different handle. The in-process Go equivalents are `kernel.NewAssistInvitation`, `Kernel.AssistDevice`, `Kernel.NewAssistGuest`, `AssistGuest.Request`, and `AssistGuest.Close`.

## API examples

Fields below use synthetic placeholders for tokens and relay credentials. Use the exact invite ID returned by the API in subsequent requests. The example expiry timestamps are illustrative integers in Unix seconds.

### 1. Guest starts an invitation and approves viewing

| Caller | Request JSON | Response fields and next step |
| --- | --- | --- |
| Guest | `{"action":"create","invite":"s_AAAAAAAAAAAAAAAAAAAAAA","code":"ABCD-EFGH-JKLM-NPQR","guestToken":"<guest-token-1>"}` | `{"invite":"s_AAAAAAAAAAAAAAAAAAAAAA","state":"waiting","expiresAt":1796200300,"pollAfter":2}`. Show the code and wait for a technician. |
| Technician | `{"action":"claim","code":"ABCD-EFGH-JKLM-NPQR"}` | `{"invite":"s_AAAAAAAAAAAAAAAAAAAAAA","state":"confirmation","technician":"Fixture technician","expiresAt":1796200120,"pollAfter":2}`. Show “Waiting for approval at the assisted device.” |
| Guest | `{"action":"status","invite":"s_AAAAAAAAAAAAAAAAAAAAAA","guestToken":"<guest-token-1>"}` | Same confirmation state. Show the account display name as supplied by the server, the requested viewing workflow, and local approval controls. |
| Guest | `{"action":"decide","invite":"s_AAAAAAAAAAAAAAAAAAAAAA","decision":"view","guestToken":"<guest-token-1>"}` | `{"state":"approved","permission":"view","lease":10,"pollAfter":2,…}`. Show “Connecting.” Both roles may now request their route. |
| Guest and technician, separately | `{"action":"handoff","invite":"s_AAAAAAAAAAAAAAAAAAAAAA"}`. Guest adds `guestToken`. | The approved status plus `handoff` with each party's own ticket. |
| Guest | `{"action":"connected","invite":"s_AAAAAAAAAAAAAAAAAAAAAA","guestToken":"<guest-token-1>"}` | `{"state":"connected","permission":"view","lease":10,"pollAfter":2,…}` after the guest reports the authenticated native connection. |
| Either participant | `{"action":"close","invite":"s_AAAAAAAAAAAAAAAAAAAAAA"}`. Guest adds `guestToken`. | `{"state":"ended","reason":"participant_ended",…}`. Both clients close local transport and discard credentials. |

An example `handoff` shape follows. The host registers and accepts on the isolated relay address using its host ticket and a locally generated 32-byte relay owner key. The viewer connects to the same address with its own viewer ticket. Use the shared password only inside the native authenticated exchange for that session. Bind the exchange to the returned session ID and the current local permission.

```json
{
  "session": "6014f1da-10b7-4dfc-9e0d-0e31baf0ad1b",
  "relay": {
    "node": "fixture",
    "endpoint": "tls://relay.example.test:443",
    "certSHA256": "<relay-pin-or-null>",
    "deviceID": "6014f1da-10b7-4dfc-9e0d-0e31baf0ad1b",
    "ticket": "<role-specific-relay-ticket>",
    "exp": 1796200089
  },
  "password": "<one-session-transport-password>"
}
```

### 2. Technician starts an invitation and the guest declines

| Caller | Request JSON | Response fields and next step |
| --- | --- | --- |
| Technician | `{"action":"create","invite":"s_BBBBBBBBBBBBBBBBBBBBBA","code":"STUV-WXYZ-2345-6789"}` | `{"state":"waiting",…}`. Show the code to the technician. |
| Guest | `{"action":"claim","code":"STUV-WXYZ-2345-6789","guestToken":"<guest-token-2>"}` | `{"invite":"s_BBBBBBBBBBBBBBBBBBBBBA","state":"confirmation","technician":"Fixture technician",…}`. Prompt for local approval. |
| Guest | `{"action":"decide","invite":"s_BBBBBBBBBBBBBBBBBBBBBA","decision":"deny","guestToken":"<guest-token-2>"}` | `{"state":"denied","reason":"host_denied",…}`. The technician sees the same status on the next poll. Show “The assisted person declined.” A new attempt needs a new invitation and guest handle. |

### 3. Technician withdraws during local confirmation

| Caller | Request JSON | Response fields and next step |
| --- | --- | --- |
| Technician | `{"action":"create","invite":"s_CCCCCCCCCCCCCCCCCCCCCA","code":"MNPQ-RSTU-VWXY-Z234"}` | `{"state":"waiting",…}`. Show the code to the technician. |
| Guest | `{"action":"claim","code":"MNPQ-RSTU-VWXY-Z234","guestToken":"<guest-token-3>"}` | `{"invite":"s_CCCCCCCCCCCCCCCCCCCCCA","state":"confirmation",…}`. Prompt for local approval. |
| Technician | `{"action":"close","invite":"s_CCCCCCCCCCCCCCCCCCCCCA"}` | `{"state":"revoked","reason":"participant_revoked",…}`. Stop waiting. |
| Guest | `{"action":"status","invite":"s_CCCCCCCCCCCCCCCCCCCCCA","guestToken":"<guest-token-3>"}` | The same revoked result applies to a late `decide`. Dismiss approval, show “The invitation was withdrawn,” and discard temporary materials. A new attempt needs a new invitation. |

## States, deadlines, and retries

- `waiting` lasts five minutes. After claim, `confirmation` lasts up to two minutes and cannot extend the original deadline. Only the guest can choose `deny`, `view`, or `view_control`. Initial authorization never includes clipboard or file access. The assisted client owns the current local permission and the display, input, and feature checks.
- `approved` means the relay handoff was provisioned and has a 90-second setup window. The guest sends `connected` only after the authorized native exchange succeeds. The `connected` response is a host report. The assistance session lasts up to 30 minutes from that report. Tickets are short-lived and the handoff is removed from the service when connected or terminal. A disconnected session needs a fresh invitation.
- Poll every `pollAfter` seconds while live. Start and renew the local permission window adding the `lease` duration to the monotonic time at which the poll started. Close all temporary transport and disable capture, input, and auxiliary channels on terminal state or lease lapse. During setup, re-check the lease before accepting a peer. Closing always stops local transport immediately. The relay validates tickets when operations begin, and the existing relay can keep a previously opened tunnel alive. The native peer must close that tunnel on lease lapse or revocation.
- Terminal reasons include `host_denied`, `participant_revoked`, `participant_ended`, `technician_unavailable`, `service_disabled`, and `waiting_timeout`, `confirmation_timeout`, `approved_timeout`, or `connected_timeout`. Stop polling on a terminal response. A claim for an unmatched, expired, or consumed code returns `not_found`; prompt for a new code. Losing a create or claim response is recoverable with the original request and principal.
- An unavailable relay or relay quota error during approval leaves the invitation in confirmation. Show the service error and allow the assisted person to retry their decision while confirmation lasts. Respect `retryAfter` after throttling. A successful retry returns the latest state; inspect it before continuing. Status, close, and the original claim retry can return a terminal result for the bound participant.

## Storage and rollout

Migration 016 adds assistance-only invitation and session tables. It requires no backfill. The invitation and guest credentials are stored by digest. Pending handoff materials are encrypted under the server master key and included in key rewrap. Terminal rows are kept for one day to support retries, with transition audits covered by the existing audit retention settings. No device records, account-directory memberships, Tailnet grants, or long-term trust are created.

Temporary assistance is off by default, including on upgrade. The server administrator can opt in under ID connection settings. Disabling temporary assistance revokes live invitations when refreshed and leaves the existing ID and relay settings intact. ID Connect and platform relay must also be enabled. To roll back the server binary, restore the automatic pre-migration snapshot using the repository's database backup procedure. Snapshot restore also rolls back other database writes made since that snapshot.

RWP-28 owns the native temporary-package entry, explicit on-site UI approval, the scoped native exchange, lease enforcement, local permission and process cleanup, and physical Windows-to-Mac verification. The Go integration test covers an actual TLS relay circuit and role/target isolation with synthetic payload. It does not exercise screen capture or remote input.
