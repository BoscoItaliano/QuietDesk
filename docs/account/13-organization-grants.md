# Organization desktop grants

An organization owner or administrator can request a desktop grant for a bound machine. When the organization requires managed conditional access, managers also need a matching approval. A delegated technician can use an approved request for a single target in the assigned group, from the registered viewer device and authorized source network within the approved time window. The account portal provides this workflow under **委派与审批**. [Organization session policy](14-organization-session-policy.md)

Grants expire within 120 seconds and can expire earlier with the associated approval or viewer verification. The host must have desktop sharing and account direct access enabled, satisfy the local account/device list, and obtain on-device approval. A desktop grant can authenticate one control channel and its associated media channels. Independent file transfer, port mapping and persistent trust require separate authorization.

## Device-signed API

All routes use `POST /api/v1/organizations/grants/` followed by the operation below. Device request signing uses the existing account wire protocol.

| Operation | Request | Response |
| --- | --- | --- |
| `issue` | `organizationId`, `machineId`, `action: "desktop"` | `id`, one-use `token`, host device UUID in `audience`, `expiresAt` in Unix seconds |
| `check` to claim | `token`, `subjectAccount`, `subjectDevice`, `action: "desktop"` | `id`, `expiresAt`, `remainingMillis` |
| `check` after claim | `id`, `action: "desktop"` | Same lease fields while valid |
| `end` | `id` | Empty acknowledgement when the authenticated host that claimed the grant reports closure. Repeating a successful report is safe. |
| `revoke` | `organizationId`, `id` | Empty acknowledgement for an authorized manager. Retries have the same effect. |

The issue and claim routes use the organization and machine snapshots from the same transaction. Checks require the authenticated audience, the exact organization revision and managed machine version, and an active subject account/device. QDAX V1 uses mode byte `3` and the target device UUID. The viewer sends `organizationToken` in encrypted V2 after validating the host certificate, UUID and transcript signature. The host verifies the viewer certificate and transcript signature before claiming the token with the attested account and device. The server consumes it once and stores its digest. Issue, claim and explicit revoke use the grant UUID as their audit target. Device deactivation or reassignment invalidates outstanding grants even if the subject later signs in again.

The host checks online at claim and again after local confirmation. Its live credential polls every two seconds with a 1.2-second request budget. Authoritative denial removes the credential and closes all attached channels. Transport failures leave an established session active only for the original monotonic lease, with a maximum offline exposure of 120 seconds from issuance. Restoring network access does not extend the lease. Full timing also depends on process scheduling and transport close delivery.

## Platforms and rollback

- **macOS** uses the normal native desktop ingress, QDAX exchange, credential store and authenticated control/media attachments. Hosts advertise `org-grant1` and `org-policy1`. Team directory selection opens an organization exchange on a signed, resolved LAN endpoint.
- **Windows and Android** can register the current signed-in installation from the selected team directory. Registration uses the existing signed machine proof and organization assignment, reusing an existing binding when present. Ordinary registrations do not run a managed agent. The normal sharing listener requires on-site approval and admits one control connection with its authenticated media channels. It rejects independent file transfer and port mapping with the same credential.
- **iOS** can connect as a viewer from the team directory. Browser transport has a separate handshake.

To disable organization access locally, disable account direct access or sharing. Older binaries refuse databases with schemas newer than they support. To roll back, restore a snapshot compatible with the target binary and reconcile subsequent grant revocations and other authorization changes before reopening. [Recovery procedure](../../server/deploy/enterprise/recovery.md) A deployed host that loses access to the check endpoint retains an existing session up to the original lease on transport errors. Previously issued grants cannot be used by the legacy QDAX modes.

Run `scripts/run-organization-grant-checks.sh` on macOS. The fixture uses loopback, temporary SQLite and process-local synthetic identities, along with the regular native QDAX and PSK control/media protocol. It observes channel closure without capturing a screen or injecting input. The offline phase uses an eight-second fixture lease and the same production expiry path. The Go fixture exercises destination and subject binding, invalid action, one-use claim, expiry, seven-minute local clock skew, account switch and membership removal.

Native Windows and Android hosts submit the signed end report after the control and media session closes. An offline host can close at its local deadline even when the end report cannot reach the service. Current reports are best effort.
