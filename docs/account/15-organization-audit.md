# Organization audit and notifications

Owners and administrators can open **审计与管理令牌** from an organization in the account portal. The activity page filters by Unix seconds, pages through matching records, and downloads the current page as CSV. The organization role is independent of the platform administration role.

## Management API

Issue a secret from the activity page with a lifetime of 1 to 24 hours. The portal shows it on issuance and stores its digest. Each manager can hold up to ten active tokens per organization and can revoke their own tokens there. Removing membership, downgrading a manager and disabling the issuer invalidate the corresponding tokens. A later promotion or account reactivation requires a new token.

Database restore invalidates every organization management bearer token in the snapshot before it replaces the target database. During isolated recovery, reconcile permissions first. An eligible organization owner or administrator then signs in, opens **审计与管理令牌**, and issues a new token for each required scope and lifetime. Replace the consumers' credentials through their normal secret channel. Ordinary server restarts preserve token lifetimes and revocations.

- `GET /api/v1/organizations/{organization}/audit` requires a Bearer token with `audit:read`. The JSON result contains `records` and an optional `next` cursor.
- `GET /api/v1/organizations/{organization}/audit/export` requires a Bearer token with `audit:export`. It streams up to 1,000 records per request by default.
- Both endpoints accept `from` (inclusive), `until` (exclusive), `before` (exclusive numeric record ID) and `limit` (1 to 100 when supplied). JSON defaults to 50 records. The default time range is the last 30 days through the current second, and the largest accepted range is 366 days. Preserve the time bounds and pass the continuation as `before`.
- API export clients should check the `X-QuietDesk-Export-Status` response trailer. `complete` is the last page. `page-limit` provides a continuation in the `X-QuietDesk-Next` trailer. Treat `interrupted` or a missing status as an incomplete transfer. Disable proxy buffering and preserve trailers for API consumers. The service rechecks permission before reading each subsequent record. Revocation cannot recall bytes already in transit or stored by the recipient.

Organization queries project only activity identifiers, action, outcome and server time. Issuance, claim, explicit revocation and a host-reported end share a grant ID. A session-end report is accepted only from the signed account and device that claimed the grant. The macOS adapter reports when it removes a credential with an attached control channel. Failed reports, offline closure, process loss and clients without this adapter can leave confirmed claims without an end record. Lease expiry does not manufacture a closure event. A claim records arrival at the host authorization check, before on-device confirmation. Legacy organization rows retain their original audit details under existing platform access rules. The organization projection uses only its fixed fields. Existing personal audit and audit retention continue on the same storage.

For signed outbound delivery to a SIEM or test ticket connector, see [Organization outbound subscriptions](17-organization-webhooks.md).

## Email

Each manager may opt in from the activity page. Notices go through the account service's configured mail sender to the manager's verified address. They cover a successful grant claim and expiry of a previously observed, online managed device's 90-second heartbeat window. A service restart discards in-memory presence observations and cannot infer an offline transition until another heartbeat is observed. Notices contain organization, managed device and correlation identifiers plus time. At delivery the worker resolves the current verified address and management permission. Delivery is attempted once per event and recipient to avoid duplicate mail after ambiguous SMTP acknowledgement. Failed attempts remain represented by the underlying activity row.

## Verification and rollback

Run `GOMAXPROCS=2 GOFLAGS=-p=2 go -C server test ./internal/{server,store} -run 'TestOrganization(Activity|AuditMigration|Visit|GrantSigned)' -count=1 -v` using Bash or Zsh. The fixture creates isolated SQLite databases, signs test requests, uses the account portal forms and sends mail through a memory-only mailbox. `scripts/run-organization-grant-checks.sh` runs the macOS loopback host and checks that the signed closure report joins to the revoked grant.

Migration 025 preserves the audit table and adds tenant metadata and indexes, token hashes, subscriptions and pending notices. To roll back code while preserving current database writes, build the previous implementation with migration 025 retained. Keep the database and encryption key paired. A schema-024 binary requires the pre-migration database backup from the same server. Stop writers and preserve the current database with a separate, consistent backup. Run the current [offline restore procedure](../../server/README.md#在线数据库备份和停机恢复) with the matching key before starting the older server. Reconcile authorization changes made after the snapshot, including membership, group and device assignments and policies, while the restored service remains isolated.
