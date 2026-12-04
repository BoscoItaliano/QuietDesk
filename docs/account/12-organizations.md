# Organizations

The personal workspace links to **Organizations** at `/me/organizations`. An active account can create an organization or accept a single-use code while signed in. The organization owner can transfer ownership to an active member. The previous owner becomes an organization administrator and can then leave.

| Organization role | Operations |
| --- | --- |
| Member | Browse the organization inventory, groups and member list. Add or remove their own bound machines. Leave the organization. |
| Administrator | Member operations, plus rename the organization, manage groups and device assignments, issue or revoke invitations, and remove ordinary members. |
| Owner | Administrator operations, plus change member roles, remove administrators, and transfer ownership. |

Site administrator privileges are evaluated separately. Site administrators access an organization through the same membership checks as other accounts. When a site administrator deletes an account through the existing account-management workflow, SQLite removes that account's membership and machines and dissolves organizations it still owns. To preserve such an organization, its owner must transfer ownership before account deletion. A disabled owner retains the ownership record and must be re-enabled before they can transfer it.

An organization assignment uses the stable managed-machine ID. The account that bound the machine remains its credential custodian and opts in to the organization. A machine belongs to at most one organization and may be in one of its groups. Removing a group leaves its machines ungrouped. Releasing a machine, losing its binding, or removing its custodian's membership removes the organization assignment. Dissolution removes the assignments of surviving accounts, whose personal machine bindings continue to work. Migration 022 starts with an empty organization catalog. Existing personal device and address-book endpoints retain their account-scoped behavior, including for a machine's custodian after assignment.

## Device-signed API

Servers advertise `features.organizations` in server info. The directory, route and write endpoints use the existing device-signature headers and fresh request nonces.

- `POST /api/v1/organizations/list` accepts `view`, optional `organizationId`, and optional `after`. Use `organizations` without an ID to list memberships. With an organization ID, use `members`, `groups`, `machines`, `personal-machines`, `team-devices`, `deployment`, or `invites`. The personal machine view returns the requesting account's active bound machines available to join that organization. The team-device view includes each eligible desktop action. Delegated technicians see their assigned device groups. Deployment and invitation metadata require a management role. Scoped replies include the caller's role, owner ID and authorization revision. Each page contains up to 25 entries in ID order. Pass `next` as `after` with the same scope and view. A missing `next` ends pagination. Pages reflect current data on each request.
- `POST /api/v1/organizations/route` takes `organizationId` and `machineId` from the team directory. An authorized viewer receives the online host device, platform, LAN addresses and port when the host is sharing and the applicable policy is supported. The viewer still needs a desktop grant.
- `POST /api/v1/organizations/write` accepts a UUIDv4 `mutationId` and an `action`. Fields used by each action are listed below. The response is `{"id":"…"}` for the affected organization, group, member, machine or invite. Resend the same body with a freshly signed request to retrieve a successful operation's receipt. A reused mutation ID with a different payload returns `organization_conflict`. A receipt acknowledges a historical write even if later operations changed the resource. Receipts remain scoped to the requesting account and are removed on account deletion.

| Action | Fields beyond `action` and `mutationId` |
| --- | --- |
| `create` | `name` |
| `accept` | `inviteCode` |
| `rename` | `organizationId`, `name` |
| `leave` | `organizationId` |
| `create-group` | `organizationId`, `name` |
| `rename-group` | `organizationId`, `targetId` (group), `name` |
| `delete-group` | `organizationId`, `targetId` (group) |
| `assign-machine`, `release-machine` | `organizationId`, `targetId` (machine) |
| `move-machine` | `organizationId`, `targetId` (machine), optional `groupId` (omit for ungrouped) |
| `set-role` | `organizationId`, `targetId` (member account), `role` (`admin` or `member`) |
| `remove-member`, `transfer` | `organizationId`, `targetId` (member account) |
| `issue-invite` | `organizationId`, `inviteCode` |
| `revoke-invite` | `organizationId`, `targetId` (invite) |

An invite code is an unpadded base64url encoding of 32 random bytes, using the same format as an enrollment token. The API client generates it once and delivers it privately to the invitee. The console generates it for the operator. Only its digest is stored with the invitation. Codes expire after 24 hours and are consumed by the first successful new membership. An account that is already a member can submit an open code without spending it. Open codes may be revoked individually.

## Desktop grant integration

Within the authorization transaction, resolve the caller using `organizations.Principal(ctx, tx, organizationID, accountID)` and the target using `organizations.Machine(ctx, tx, organizationID, machineID)`. The latter returns the organization, group, custodian, bound device UUID, machine identity version, and organization authorization revision. Resolve both against the same organization and snapshot. The revision advances when membership, roles, ownership, custodian status, or machine access relationships change, including database cascades. A detached/revoked binding drops the assignment, and a disabled custodian's machine is ineligible for authorization. RWP-47 supplies the resource and membership state. Shared remote-session authorization uses [organization desktop grants](13-organization-grants.md).

## Rollback

Take a database and master-key backup before an upgrade. When upgrading an existing older schema, the server writes a SQLite snapshot beside the database before migration. A downgrade requires a snapshot compatible with the target binary, its matching master key, and reconciliation of later access changes before reopening. [Backup and recovery](../../server/README.md#升级备份和恢复)
