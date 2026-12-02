# RWP-23 Wake relay integration

The account service advertises `features.wakeRelay` in server discovery. Both the
target and its relay use [confirmed managed machine identities](managed-machines.md).
Resolve the personal directory entry's managed machine and use its UUID. Site
IDs and idempotency keys are caller-generated lowercase UUIDv4 values. Site IDs are
opaque, account-local labels. Network addresses and subnet prefixes play no
part in selecting a relay.

## Owner operations

Send signed requests to `POST /api/v1/wake/owner` using an active personal
device. The Go entry point is `Kernel.WakeOwner`. Native clients can use the
existing account JSON bridge with operation `wake.owner` and these parameters:

| Action | Fields | Result |
| --- | --- | --- |
| `site` | `machine`, `site` | Assign a confirmed machine to a site. Omit `site` to remove the assignment. Moving or removing a machine removes affected MAC registrations and revokes their outstanding jobs. |
| `register` | `machine`, `site`, `proxy`, `mac` | Explicitly authorize the named relay for a target. Both machines must already belong to the same site. Re-register after a MAC or relay change. An identical registration preserves outstanding jobs. |
| `unregister` | `machine` | Remove the MAC and relay authorization and revoke outstanding jobs. The site assignment is retained. |
| `list` | No additional fields | `members` returns the account's machine/site assignments, with optional `proxy` and canonical `mac` for registered targets. An empty list can be omitted. |
| `create` | `machine`, `key` | `job` holds the accepted request. Retrying a key returns the current view of the original job. A key already used for a different target conflicts. Distinct keys for the same outstanding target also resolve to that job. |
| `inspect`, `cancel` | `id` | `job` holds the current view. Cancel marks outstanding work revoked. Read and retry are safe after cancellation. |

For `register` and `create`, inspect `reason` when no job is returned. An
empty reply is normal for a successful registration. Site mismatch, missing
registration and missing proxy use `site_mismatch`, `not_registered`, and
`no_proxy`. Rate limiting uses the account API's `rate_limited` error. Each
account can use up to 12 new successful keys in 60 seconds, including aliases;
starting a new task on the same target also has a 10-second cooldown. An
authorized proxy may be temporarily absent. The job can wait for its return
until the 120-second task deadline.

The owner can display `pending` as accepted and `claimed` as awaiting a receipt.
Show `sent` only after the relay reports a successful UDP write. `online`
requires the intended target's separate authenticated heartbeat. `timed_out`
preserves any `sentAt` evidence. A claimed task with no receipt uses
`dispatch_unknown`. `failed` and `revoked` carry reasons such as
`no_interface`, `send_failed`, `site_mismatch`, `authorization_revoked` or
`canceled`. An unsuccessful or absent target heartbeat provides no evidence
about the target's BIOS, network adapter, power state, or VLAN reachability.

## Runtime and native bridge

Run the relay only while the platform has an explicitly enabled local mapping
from the authorized site UUID to its LAN interface. Revalidate the mapping on
local network changes before polling again. Use a separate runtime tied to
that server and machine credential. Keep the credential in platform-protected
storage. The bridge uses the ordinary `{id,op,params}` envelope. The machine
operations are:

- `machine.new` generates `{uuid,seed}`, where the seed is standard padded
  Base64. Store it locally and keep it out of logs and UI state.
- `machine.reservation` takes `{credential,deviceUUID}`. Send its public reply
  with `machine.owner` to reserve. The existing proof and owner confirmation
  flow still applies.
- Use `account.machines.manage` for a managed-machine owner request. The initial wake bridge spelling `machine.owner` aliases the same operation.
- `machine.report` takes `{credential,request:{version,role?}}`. Calling it on
  each normal target heartbeat automatically completes any wake challenge.
- `wake.relay` takes `{credential,version,site,interface}` and processes at most
  one dispatch. An empty result means no pending work for that identity. The
  Darwin/Linux adapter binds the UDP socket to the configured interface and
  source IPv4 address. It computes the directed broadcast from that interface
  and writes one magic packet to UDP/9. An unavailable or ambiguous interface
  produces `no_interface`. There is no global broadcast fallback. The
  existing manual LAN wake flow is separate.
- `wake.runtime` takes `{credential,request:{version,site,id?,reason?}}`.
  This is the signed `POST /api/v1/wake/runtime` entry point
  (`Kernel.WakeMachine`) for an approved platform-owned runtime. Use it only
  with a local sender that can pin egress to the configured site interface.
  Windows uses the managed service and its protected confirmed machine
  credential. Android can request wake from its device directory while in the
  foreground. It has no managed wake relay runtime.

A runtime request with no `id` atomically claims one pending job for that
proxy/version. Only the first claim returns the enrolled MAC and a relative
`budgetMillis` of at most 5000. Match the returned proxy, version and site to
the locally configured binding, subtract the whole elapsed request time from
the grant, and send at most once. Send the receipt with the job `id` and the
same version/site. Omit `reason` for a successful UDP write; report
`no_interface` or `send_failed` for local failure. Retry a lost receipt with
the same ID if its outcome is known. A lost grant is never issued again.
Revocation or expiry committed before claim prevents the grant. A grant
already returned can race with revocation for the remainder of its dispatch
budget. Revocation closes the task and ignores late receipts. Socket writes
already underway cannot be withdrawn.

After a successful send receipt the service can attach an opaque
`wakeChallenge` to the target's next signed live machine heartbeat. The
compatible kernel echoes it in a second signed live heartbeat as `wakeProof`.
The service consumes it within the same job's deadline and checks the target
machine identity and version. The proxy, an old presence snapshot and a
heartbeat recorded before the receipt cannot complete the job. An older target
that does not echo the challenge leaves the job at sent until timeout.

### Windows managed service

In the device directory, open **Device actions → Site wake** for a confirmed
machine. Site settings create or assign a site and authorize a known agent by
machine UUID with the target MAC. The server returns site memberships and
registrations. The local agent configuration is checked on the relay machine.

On the authorized Windows relay, with the managed service running, an
administrator can submit
`QuietDeskMachine.exe wake-enable <site-uuid> "<interface-name>"`.
`QuietDeskMachine.exe status` reports the selected site and any local issue.
The interface must be up, support broadcast, have one usable IPv4 address and
have a Windows network identity. The service retains the interface GUID, network
GUID, source address and directed broadcast in its protected enrollment state.
Changing the local binding pauses polling until the configured network returns
or an administrator explicitly binds the replacement. Egress uses Winsock
`IP_PKTINFO` to set the interface and source address for the directed broadcast.
`QuietDeskMachine.exe wake-disable` stops local dispatch. Revoke the target's
owner authorization as well when removing the relay from a site.

## Migration and verification

Migration 018 adds empty wake tables and invalidation triggers. It preserves
all pre-existing accounts, personal devices and machine bindings without
backfill or automatic enrollment. Jobs and all associated idempotency aliases
expire from storage 24 hours after the task deadline. Site assignments are
cleared for retired machines and inactive accounts. Remove the registrations
to disable the feature for an account. A binary rollback to schema 017 uses
the private pre-migration backup and therefore also rolls back subsequent
account writes.

`TestWakeRelayUsesSiteAndFreshTargetProof` exercises signed requests against
a loopback service and SQLite. `TestWakeNativeRelayUsesLocalSubnetAndOneSignedReceipt`
uses two simulated interfaces with the same 192.168.1.0/24 and intercepts the
packet. `TestWakeKernelCompletesOnlyAfterTargetHeartbeat` exercises the signed
kernel flow end to end with a simulated UDP receipt. Run `TestWake` in the
account and server packages for these checks, the JSON bridge, and migration.
Physical hosts, public internet, broadcast delivery across VLANs and target
firmware wake capabilities require separate authorized hardware tests.
