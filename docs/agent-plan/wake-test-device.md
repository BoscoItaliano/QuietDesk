# RWP-91 test-device wake receipts

The isolated combination is one explicitly enrolled test computer, one
confirmed relay machine in its existing RWP-23 site, and one manually bound
simulated wake device. The fixture has an in-memory outlet and a simulated
WoL sender. Its signed account, relay and target requests go to a loopback
service with disposable SQLite storage. The simulator is compiled only into
the test. The stock server does not set the `WakeTestDevices` route option.
No native screen, physical adapter, remote device discovery or KVM session
is enabled by this change.

## Binding and dispatch

- With the test option enabled, the existing signed `wake.owner` register
  request accepts an optional `testDevice` UUID alongside the target, site,
  relay and MAC. Assign a new UUID when changing the local device mapping.
  The relay must provision the same site, device, target and MAC locally.
  A relay/device binding can identify only one target at a time. The owner can
  check the mapping with `list` and remove it with `unregister` or a site
  change. Existing machine re-pairing and account retirement rules also
  revoke pending work.
- The operator must explicitly confirm the site, the selected computer and
  the test device before calling `create` with a new idempotency key and the
  registered `testDevice` UUID. The server checks that value against the
  current registration. An older client omitting it cannot start a test job.
  Retrying the same key for the same computer and device returns the original
  job. A matching alias for an outstanding job coalesces into it.
- The signed `wake.runtime` test poll uses the relay's existing machine
  identity and version, site and provisioned `testDevice`. Check the grant
  against the full local binding and deduct request time from the existing
  five-second maximum window. Polling without a test UUID only claims
  ordinary WoL jobs. Use the granted job ID for the single dispatch. If
  delivery of the receipt is uncertain, retry the receipt only. A grant
  remains one-shot and cannot be reissued after a lost response.
- The first valid receipt is immutable. Unregistering or canceling before
  the claim blocks dispatch. If a grant is already in flight, revocation
  closes the job and ignores later receipts. An operation the relay already
  executed cannot be recalled.

## Evidence in the owner response

| Field | Meaning |
| --- | --- |
| `testReceipt.provider` | The authorized test relay reports the provider's command acknowledgment as `confirmed`, `rejected`, or `unknown`. |
| `testReceipt.forwarded` | True when the relay has positive evidence of WoL forwarding. With no positive evidence, it is false. |
| `testReceipt.power` | Separately observed outlet output, `on`, `off`, or `unknown`. Output does not establish whether the computer booted. |
| `sentAt` | Recorded only when the receipt reports WoL forwarding. |
| `onlineAt` | Recorded only after the target answers a fresh authenticated challenge issued after forwarding or provider confirmation. |
| `reason` | A timeout without dispatch evidence remains `dispatch_unknown`. A provider rejection without forwarding is `test_device_provider_rejected`. Earlier positive evidence survives timeout. |

The test relay can legitimately report provider confirmation and an observed
powered outlet with no WoL forwarding. The fixture also exercises forwarding
while outlet output reads off, and a disconnected provider that leaves power
and dispatch unknown. Each result is an assertion from the provisioned relay.
A future provider must supply separate evidence for each applicable field.

## Hardware entry criteria

A real wake box needs a model and supported firmware, independent standby
power, and a relay on the correct LAN/VLAN, with documented feedback for
actual WoL egress. A real smart outlet also needs a documented command API
with read-back of that outlet's output. Check outlet rating, workstation
AC recovery settings, and the provider's documented account or local
credential requirements with the owner on the isolated bench. A provider
command acknowledgment alone cannot establish outlet state. Power off, toggle,
power cycling, and reset are outside this implementation.

A KVM requires independent bench verification of video capture and
authenticated keyboard and pointer transport. It also needs the exact model,
firmware, its own power, HDMI and USB wiring, and documented account or local
credential requirements. The wake receipt carries no KVM availability signal.
No vendor, hardware, external network, or real credentials were used.

## Verification and rollback

From `server`, run
`go test ./internal/server ./internal/store ./e2e -run '^TestWake' -count=1`.
`TestWakeTestDeviceReceipts` exercises the signed loopback fixture and
`TestWakeMigrationPreservesVersion35RegistrationAndReceipt` checks migration
036 with an existing WoL enrollment, sent job and idempotency key. The
ordinary signed WoL tests cover existing clients and the default-disabled
test route. The existing account relay tests run from `account` with
`go test ./... -run '^TestWake' -count=1`.

Disable the test route option and unregister the test binding; ordinary WoL
can still be registered for the same computer. To roll back the server binary
to schema 035, restore the private pre-upgrade database backup. That database
rollback also rolls back subsequent writes.
