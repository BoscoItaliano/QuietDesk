# Managed machine identity (RWP-04)

The account service advertises `features.managedMachines` in `GET /api/v1/server/info`. Migration 017 adds an account-owned machine registry. Existing devices retain their UUID, NID, keys, routes, and presence rules. The migration leaves their machine association empty.

## Provision and confirm

Use an account kernel with an active device session for owner operations. The machine runtime can use a separate kernel pointed at the same server, including before desktop sign-in. Keep the runtime's machine UUID, Ed25519 seed, and version together in platform-protected storage. Use a separate credential per server and per machine installation. Hand the owner only the reservation request, which contains the public key. Keep account passwords and personal installation credentials out of the machine runtime.

Native owner UIs can dispatch `account.machines.manage` through the existing account bridge. Pass the owner request as `params`; the result is a managed machine status. The machine runtime signs separately using its protected machine identity.

The Go end-to-end fixture in `server/e2e/managed_machines_test.go` runs the following sequence through signed HTTP against an isolated SQLite account service.

```go
credential, err := kernel.NewMachineIdentity()
// Check err and persist the credential on the machine.
reservation, err := credential.Reservation(personalDeviceUUID)
// Check err and transfer reservation to the owner.
pending, err := owner.ManageMachine(ctx, reservation)
// Check err and provide pending.Version to the machine.
proved, err := machine.ReportMachine(ctx, credential, wire.ManagedMachineRuntimeRequest{
    Version: pending.Version,
})
// Check err. The owner reviews the nominated device and proved identity.
bound, err := owner.ManageMachine(ctx, wire.ManagedMachineOwnerRequest{
    Action: wire.MachineConfirm, ID: pending.ID, Version: pending.Version,
})
// Check err and start periodic reports when the runtime is ready.
online, err := machine.ReportMachine(ctx, credential, wire.ManagedMachineRuntimeRequest{
    Version: bound.Version, Role: wire.MachineAgent,
})
```

The examples below use the existing signed-request headers, nonce, clock tolerance, and error envelope. The public key uses unpadded base64url Ed25519 encoding. The runtime signs with the nominated machine credential. Owner requests are signed by an active personal device in the owning account.

| Endpoint | Example body | Result |
| --- | --- | --- |
| `POST /api/v1/managed-machines/owner` | `{"action":"reserve","id":"<machine UUID>","deviceUUID":"<personal UUID>","signPub":"<public key>"}` | `pending`, with a version and a five-minute deadline |
| `POST /api/v1/managed-machines/runtime` | `{"version":1}` | Proof of possession moves `pending` to `proved`. Later calls read the current machine state |
| `POST /api/v1/managed-machines/owner` | `{"action":"inspect","id":"<machine UUID>"}` | Owner review of state, target, version, and live or last role |
| `POST /api/v1/managed-machines/owner` | `{"action":"confirm","id":"<machine UUID>","version":1}` | Moves the proved proposal to `bound`. Resending the same confirmation returns that binding |
| `POST /api/v1/managed-machines/runtime` | `{"version":1,"role":"agent"}` | Records a 90-second heartbeat from the running background agent |
| `POST /api/v1/managed-machines/runtime` | `{"version":1,"role":"host"}` | Records a heartbeat from the runtime while its host is actually running |
| `POST /api/v1/managed-machines/runtime` | `{"version":1,"role":"offline"}` | Ends the current lease immediately and retains the last live role |
| `POST /api/v1/managed-machines/owner` | `{"action":"unlink","id":"<machine UUID>","version":1}` | Detaches the identity, clears association and presence, and advances the version |
| `POST /api/v1/managed-machines/owner` | `{"action":"revoke","id":"<machine UUID>","version":1}` | Permanently retires the machine credential and advances the version. Use this to cancel expired proposals |

Use the returned version throughout. Each personal device can have one binding and one proposal. After unlink or revocation, a replacement requires a new UUID and key and explicit owner confirmation. Repeating the most recent unlink or revoke with its original version returns the terminal state. A repeat heartbeat with freshly signed headers renews the lease. Reusing the original signed headers is a replay. A new reservation for the target retires any expired proposal atomically. Conflicting bindings and stale owner versions use `device_conflict`. Runtime calls with a detached or revoked credential use `device_revoked`. Account switches or personal-device revocation detach both proposed and bound identities. The owning account can still inspect or revoke the detached entry. Account deletion removes the registry rows through the existing account cascade.

## Directory and downstream use

`GET /api/v1/devices` includes an optional `managedMachine` object on the linked personal device. It contains the machine UUID, version, and any live and last roles, plus timestamps. The Go kernel exposes the object on the peer snapshot. The status of the existing personal device and the routing fields keep their established meaning. A machine heartbeat neither supplies a route nor confers permission to view or control a desktop. Callers should report `agent` until the host is running and change the role after the host stops. Local platform authorization remains required for capture and input.

- **07 / 14** Use the runtime request from the background service and keep the credential across service restarts. Losing the credential requires a new enrollment. Indicate control and viewing availability based on the local host and current user permissions.
- **23** [Wake relay integration](wake-relay.md) uses a challenge sent after a successful relay receipt. Only the target machine UUID and version can confirm it through a fresh signed heartbeat. Owner inspection returns server-received `lastSeen` independent of personal-device presence.
- **24 / 47** Persist the server and typed reference. Use `DirectoryDevice.Reference()` for a personal UUID and `ManagedMachinePresence.Reference()` for a machine UUID. Resolve within the owning account. Pairing state and device names do not determine identity. A reinstall that loses the credential creates a distinct machine reference. Future organization ownership or delegation needs its own authorization.

## Rollback

The store creates its existing private backup before applying migration 017. Old binaries reject newer database versions. A binary rollback requires the pre-migration backup, which also rolls back later account writes. Existing personal clients can continue using the upgraded service without using the new feature. Owners can stop managed presence by unlinking or revoking the machine.
