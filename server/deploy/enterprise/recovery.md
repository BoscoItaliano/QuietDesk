# Private account service and cold standby recovery

## Choose the deployment

Use one QuietDesk account writer on a local volume. The [Linux service](../linux/README.md) and [Compose deployment](../../README.md) both support online database backups. For a small site, use that one node and retain tested snapshots off the host. A site with a standby keeps its account service and automatic restarts disabled until an operator authorizes promotion. Both sites must be able to serve the same client HTTPS origin, with a trusted certificate chain and any enrollment leaf pin coordinated in advance.

Use the existing [managed enrollment workflow](README.md) for private clients. Provision a short-lived enrollment credential through the protected file channel and stage rollout using installation receipts. Account database capacity, Headscale account and node slots, and relay circuit capacity are separate limits. Cloud desktops, seats, metering and billing integration require a separate pilot.

The account process takes a local writer lock before opening or migrating the database. A second current-version `serve` process on the same directory is rejected. Online backup and well-defined administrative CLI operations retain their normal behavior. Restore and key rewrap need the separate, exclusive maintenance lock, so stop the service before either. Keep both lock files in place. Use one local filesystem directory per database, with permissions restricted to the service account. The writer lock applies to cooperating versions of the binary within that directory. Older binaries, independently mounted copies, and separate hosts require external fencing. Use neither a shared remote SQLite volume nor a load balancer distributing writes between copies.

The account writer owns authorization and outbound workers. Headscale owns its registrations and policies, and a relay owns its active circuits. Retain the RWP-48 host-side scope, audience, expiry and local permission checks. A recovered account database cannot recover live transport, in-memory pollers, or prove that a client has already seen a revocation. Reconcile security changes newer than the snapshot before admitting clients. Verify that new scoped grants and revocations behave correctly, including a previously revoked device or account, and have clients reconnect. Treat disconnected clients according to their existing lease expiry.

## Prepare a recoverable standby

1. Record the active host and the person authorized to promote a replacement. Use a single incident record or other independently reachable operator lock to record the current writer, backup ID, key version and authorized routing change. Disable standby autostart and updater jobs. Keep a verified release executable or pinned image for each supported database schema.
2. Take the database snapshot using `quietdesk-server backup --out NEW_PATH` with the usual service data directory and master key arguments. Record when the command started and completed. Transfer the completed snapshot and its checksum to protected off-host storage. Retain the matching master key and TLS certificate/key via separate controlled storage. Include Headscale configuration and data, relay state, and private integration configuration in their own recovery plans. Verify availability and consistency of these dependencies with the account recovery point.
3. On the standby, prepare the service user, local state directory, tested executable and matching key file. Leave ingress closed and outbound traffic blocked by the host firewall or equivalent isolation outside the application. SMTP may be configured in the recovered database. Blocking inbound traffic alone allows background workers to start.
4. Rehearse restore on a scratch service and record readiness time, validation time and the newest business record recovered. Include schema compatibility and free disk space for the snapshot, staging file, WAL, and automatic pre-upgrade snapshot.

## Promote and reopen

1. Withdraw ingress to the old writer and block its outbound integrations. Stop the service and disable restart on the old host. Verify it is stopped using an independent management path. If it is unreachable, fence it through a trusted power or infrastructure control plane and confirm success. A timed-out health probe or a DNS change is insufficient evidence. Keep both sides closed when fencing cannot be confirmed. Record the decision in the incident record before promoting the standby.
2. Verify the snapshot against its recorded checksum. With the standby service stopped, run the existing restore command as its service user. For example, on a Linux installation with shell variables already set to the prepared paths:

   ```sh
   sudo -u quietdesk-server /opt/quietdesk-server/quietdesk-server restore \
     --data-dir "$standby_state" --master-key-file "$matching_master_key" \
     --in "$verified_snapshot"
   ```

   Leave the service stopped if restore fails. A wrong master key or unsupported schema requires the matching key or executable. Keep the snapshot intact for retries. Use the [deployment recovery commands](../../README.md#在线数据库备份和停机恢复) for Compose.
3. Before startup, inspect outbound queue state on the stopped standby. A read-only inspection with SQLite can show counts without printing addresses or credentials:

   ```sh
   sqlite3 -readonly "$standby_state/quietdesk.db" \
     'SELECT state, count(*) FROM organization_webhook_deliveries GROUP BY state;
      SELECT count(*) AS queued_email_notices FROM organization_notice_delivery;'
   ```

   These tables exist on current schemas. For older snapshots, inspect the available tables and account for migrations. Preserve the snapshot for reconciliation. An enabled SMTP worker can consume a pending notice even when the firewall blocks sending.
4. Start on the isolated standby. From an authorized probe, check `GET /healthz` over trusted HTTPS. Expect HTTP 200 and `ok`, `database`, and `keys` all true. Check `GET /api/v1/server/info` against the recorded server identity and certificate/ticket signing public keys. Compare the newest recovered audited business record with the incident timeline. Health does not cover traffic ownership or downstream dependencies.
5. Reconcile access before reopening. Compare users, organization roles, device assignments, grants, deployment invites, sessions and policy revisions against changes made after the snapshot. Reapply security changes through the existing controls, particularly removal, revocation, consumed enrollment codes and lost-device response. On schemas containing these features, restore revokes organization management tokens and selected desktop grants, deletes integration API keys and registered passkeys, and closes session notes and clears their bodies. Issue replacement integration credentials and have affected users register their passkeys again before resuming workflows that require them. Verify the previous management bearer is denied and a newly issued least-scope bearer works only for its own tenant. Run a managed-enrollment pilot after reconciling outstanding invites.
6. Reconcile outbound effects before enabling egress. Restore revokes existing webhook subscriptions, clears their signing keys and cancels their pending or leased work. Compare receiver cursors, audit records and idempotency keys against deliveries the receivers already committed. Disable old keys at the receivers and create new subscriptions after review. For other integrations, inspect their own queues and destinations. In particular, restored organization email notice rows can still be processed by the SMTP worker. Keep outbound SMTP closed until pending notices and recipients are reviewed and duplicate delivery is acceptable. Isolate the service before startup so workers cannot reach real receivers during inspection.
7. Reopen only the promoted writer at the original HTTPS origin. Validate signed operations, Headscale route/grant behavior and relay health from an authorized client. Record RTO through successful workflow validation and RPO as the latest confirmed recoverable commit or the conservative snapshot-start-to-failure interval. Track user recovery, DNS and network convergence independently.

## Rollback and expansion

Before any new writes on the standby, return ingress to the old service only after fencing the standby and confirming that the old service is eligible to resume. Once the standby has accepted writes, fail back by fencing it, taking a fresh offline snapshot and restoring that snapshot on the return host. Repeat the recovery checks and credential reissue before re-opening. Keep the previous history for reconciliation. For a binary that cannot open the new schema, restore the verified pre-upgrade snapshot using a compatible binary and corresponding key. Record all writes abandoned after that recovery point.

Expand Headscale through the account console. Add a healthy instance with a different control URL, set account and node limits, and enable **Stop allocation** on the old instance. Existing assignments remain eligible to serve their accounts. Test new allocation with a synthetic account and migrate existing accounts in small batches. Read the target policy and client route back before advancing the batch. If a migration has not finished, roll it back in the console and verify the source assignment. Port and route continuity depend on the state of client registration and grants. Expand independent relay nodes as required and verify new ticket routing. Existing circuits remain tied to the relay handling them.

## Capacity health and rehearsal

Scrape authenticated `/metrics` from the private management network. Track per-route request and error deltas, online devices, active sessions and event long polls. Pair them with CPU, RSS, disk free space, SQLite plus WAL growth, and backup duration. Compare Headscale grants and policy write latency against account/node limits. The console warns at 80% of an instance allocation limit. Probe Headscale and relay availability separately. A healthy `/healthz` response only checks the database and signing keys.

Run the synthetic recovery and Headscale allocation drills from the repository root:

```sh
mkdir -p "$PWD/work/rwp93" "$PWD/outputs/rwp93"
export GOMAXPROCS=2 TMPDIR="$PWD/work/rwp93" GOTMPDIR="$PWD/work/rwp93"
go -C server test -p 1 ./cmd/quietdesk-server ./internal/lines \
  -run '^(TestSingleWriterRecoveryDrill|TestPublicNetworkExpansionAndRollback)$' -v -count=3
```

For a short account load and health check, use a fresh filename:

```sh
QUIETDESK_CAPACITY_OUTPUT="$PWD/outputs/rwp93/account-smoke.json" \
QUIETDESK_CAPACITY_SCRATCH="$PWD/work/rwp93" \
QUIETDESK_CAPACITY_REVISION="$(git rev-parse HEAD)" \
QUIETDESK_CAPACITY_DEVICES=20 QUIETDESK_CAPACITY_ACCOUNTS=4 \
QUIETDESK_CAPACITY_SECONDS=12 QUIETDESK_CAPACITY_HZ=1 QUIETDESK_CAPACITY_LOGIN_WORKERS=2 \
go -C server test -p 1 ./e2e -run '^TestQuietDeskAccountCapacity$' -count=1 -timeout 3m -v
```

The recovery drill runs real account server code in separate loopback processes against synthetic databases in separate directories on one host. It tests shared-directory lock contention, explicit process fencing, wrong-key refusal, takeover, credential reissue and failback. The Headscale expansion drill uses two loopback API doubles. These exercise manual cold-standby recovery and control-plane placement. Physical host and disk loss, control-plane or network partition, independent fencing, WAN/DNS/TLS failover, delivery to real receivers, relay failover and live client recovery require physical acceptance before using HA or multi-host availability claims.
