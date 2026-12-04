# Organization outbound subscriptions

An organization owner or administrator can open **审计与管理令牌** → **出站订阅** and register up to ten active HTTPS destinations. A subscription has one scope and one destination. It starts with new matching audit rows. The server validates destination syntax when saving and uses the shared outbound client to validate every resolved address before connecting, pin resolution to the validated address, verify TLS, and block redirects. Supply credentials through the signing key. Keep credentials out of the destination URL.

| Scope | Events |
| --- | --- |
| `audit:export` | The organization governance, grant, policy, machine enrollment, and offline audit events listed in [migration 029](../../server/internal/store/migrations/029_organization_webhooks.sql). Enabled managed-device health monitoring also emits disk-pressure, disk-recovery and agent online/offline events. [Health delivery trigger](../../server/internal/store/migrations/032_managed_health.sql) |
| `helpdesk:signal` | One signal for each committed helpdesk ticket creation. A repeated helpdesk mutation produces one audit row and one delivery per subscription. |

Each JSON envelope contains `version` (currently 1), `id`, `auditId`, `organizationId`, `scope`, `action`, `outcome`, and `at` (Unix seconds). The envelope omits actor and resource identifiers, ticket fields and IDs, session content, credentials, and audit details. SIEM consumers can join a delivery to the organization's authorized audit CSV using `auditId`, then compare action, outcome, and timestamp.

## Receiver contract

Verify the expected organization and scope as well as the signature. Treat the displayed signing key as UTF-8 bytes. Compute HMAC-SHA256 over `v1\n<key-id>\n<timestamp>\n` followed by the exact request body. Compare the resulting lowercase hexadecimal digest in constant time with the value after `v1=` in `X-QuietDesk-Signature`. The other headers are `X-QuietDesk-Key-ID`, `X-QuietDesk-Timestamp` (Unix seconds for the attempt), and `Idempotency-Key` (the signed event `id`). Reject timestamps outside your verification window and keep receiver clocks synchronized.

Treat an event as acknowledged after its side effects and idempotency key are durably committed. Return 2xx for both a newly committed event and an already committed duplicate. Persist the key with the effect as one atomic operation. Events from the same organization can arrive out of order. A retry or manual replay retains its original ID and receives a fresh signature. The local test ticket connector in [webhook_test.go](../../server/internal/events/webhook_test.go) demonstrates this contract with a separate SQLite receiver database.

## Delivery and recovery

The delivery page uses an exclusive audit ID cursor per destination. The dead-letter view filters the same queue to dead deliveries. The page shows each pending, delivered, cancelled, or dead delivery and its completed attempt count and latest HTTP status. A missing status represents an attempt without an accepted HTTP response. Non-2xx responses and transport errors are retried, starting at 15 seconds and doubling after each completed failure. For HTTP 429 and 503, a valid `Retry-After` can increase that delay up to 24 hours. After eight completed failures the delivery becomes dead. An administrator can replay a dead or delivered row while its destination remains active. Audit retention also removes its delivery records and ends their replay window.

Copy the signing key when creating or rotating the subscription. It is displayed once and stored encrypted with the server master key. New claims use the current key ID. During a rotation, provision the new key at the receiver and retain the previous verifier until the preceding in-flight request window has elapsed. A rejected request remains eligible for retry under the current key until it reaches the dead state.

Revoking a subscription, removing or demoting its creating administrator, or disabling the creator account stops future claims and cancels its queued work. An HTTP attempt already claimed can still reach the destination. Stop accepting its key on the receiver when revoking access there. Ordinary server restarts preserve queues and expired attempts can be reclaimed. A database restore revokes every subscription and clears its signing material in the staged database. Reconcile memberships, audit cursors, and prior deliveries in isolation before creating new subscriptions. Restored subscriptions stay revoked and new subscriptions start with new audit events.

For a binary downgrade, stop the server and restore a verified snapshot compatible with the target binary using the corresponding master key. The pre-upgrade snapshot predates all writes made after the upgrade. Check organization authorization again after restore and reissue required management credentials.
