# Personal address book contract for RWP-25 and RWP-26

Use the existing account JSON bridge for these operations. Each request has a nonzero client request `id`, an `op`, and a `params` object. The bridge returns the same `id` and either `result` or `error`. The server advertises optional `features.addressBook` in server discovery and the kernel snapshot. `account.addressBook.scope` also checks feature availability, so a native caller can use it even before adding the feature to its snapshot type. A logged-in client on a previous server receives `address_book_unsupported` and can continue using its existing directory and local records.

## Scope and incremental pull

```json
{"id":1,"op":"account.addressBook.scope","params":{}}
{"id":1,"result":{"serverID":"0123456789abcdef0123456789abcdef","accountID":"a0000000-0000-4000-8000-000000000001"}}
{"id":2,"op":"account.addressBook.pull","params":{"scope":{"serverID":"0123456789abcdef0123456789abcdef","accountID":"a0000000-0000-4000-8000-000000000001"},"after":0}}
{"id":2,"result":{"entries":[],"cursor":0,"more":false}}
```

Scope lookup is local and works while the network is unavailable if the kernel still has a logged-in session. Key the cache, pull cursor, and pending edits by the exact scope. Clear the visible book and cancel or ignore pending results upon logout, server change, or account change. Apply a result only to its captured scope and view generation, even when a user logs back into the same account. The bridge has no address-book cache or outbox. Clients own offline edits and their persistence and must send a draft with the scope captured when it was made. A missing session returns `not_logged_in`, a mismatched scope returns `invalid` at the bridge, and signed HTTP requests using another scope return `bad_request`.

Pull from `after: 0` into a new cache for a full rebuild. Each page includes up to 64 latest entries, in ascending version order. Apply them by reference and version, then persist the resulting cache and `cursor` together. Follow `more` using the last page cursor, and use that cursor for subsequent pulls when `more` is false. If a page has `reset: true`, discard the old entries and same-scope cursor before applying that page. Ahead-of-head cursors trigger this reset. Changes during a paged pull can appear on a later page. Intermediate edits can coalesce. Receipts from writes can update an individual entry but must never advance the pull cursor. When applying a receipt to a cached entry, ignore any receipt older than that entry.

## Stable references and fields

| Reference kind | ID | Writable value |
| --- | --- | --- |
| `personal` | `DirectoryDevice.Reference()`, using the account directory device UUID | `alias`, `groupID`, `tags`, `pinned` |
| `machine` | `ManagedMachinePresence.Reference()`, using the managed machine ID | `alias`, `groupID`, `tags`, `pinned` |
| `group` | Client-generated UUIDv4 | `name` |

A reference key is the pair of `kind` and `id` inside the scope. A personal device and a machine bound to it have separate references. Associate the app's existing local records using established identity matching, never a name, address, or row position. Creation of a device entry requires an active personal device or bound machine in that account. Existing device metadata remains available when its reference is absent from the current directory. Display availability and initiate connections using the live directory and its normal permission checks. A tombstone removes only address-book metadata.

Alias, group name, and tag text follow the device name limit of 64 Unicode code points and exclude control characters and whitespace-only text. An empty alias falls back to the existing display name. An empty or absent `groupID` means ungrouped. A nonempty `groupID` references an existing group in the same scope. Tag lists have at most 16 distinct entries. Omitted tags and pin map to an empty set and false. When a group is deleted, display references to it as ungrouped. The stored group IDs can be retained through other device edits. Restoring that group under the same ID restores its membership, and explicitly clearing a device's `groupID` removes its membership.

The signed routes are `POST /api/v1/address-book/pull` and `POST /api/v1/address-book/write` with the same request and result objects. The registered-device signature and active account are required. The signed routes reject unknown JSON fields. Typed bridge requests project only the fields in this contract. Keep account passwords, machine credentials, pairing material, and invitation tickets out of the client cache, pending edits, and all free-text fields.

## Write, retry, and resolve

```json
{"id":3,"op":"account.addressBook.write","params":{"scope":{"serverID":"0123456789abcdef0123456789abcdef","accountID":"a0000000-0000-4000-8000-000000000001"},"mutationID":"b0000000-0000-4000-8000-000000000001","ref":{"kind":"personal","id":"d0000000-0000-4000-8000-000000000001"},"baseVersion":0,"value":{"alias":"Workshop Mac","tags":["lab"],"pinned":true}}}
{"id":3,"result":{"applied":{"ref":{"kind":"personal","id":"d0000000-0000-4000-8000-000000000001"},"version":1,"deleted":false,"value":{"alias":"Workshop Mac","tags":["lab"],"pinned":true}}}}
{"id":4,"op":"account.addressBook.write","params":{"scope":{"serverID":"0123456789abcdef0123456789abcdef","accountID":"a0000000-0000-4000-8000-000000000001"},"mutationID":"b0000000-0000-4000-8000-000000000002","ref":{"kind":"personal","id":"d0000000-0000-4000-8000-000000000001"},"baseVersion":1,"delete":true}}
{"id":4,"result":{"applied":{"ref":{"kind":"personal","id":"d0000000-0000-4000-8000-000000000001"},"version":2,"deleted":true,"value":{"alias":"Workshop Mac","tags":["lab"],"pinned":true}}}}
{"id":5,"op":"account.addressBook.write","params":{"scope":{"serverID":"0123456789abcdef0123456789abcdef","accountID":"a0000000-0000-4000-8000-000000000001"},"mutationID":"b0000000-0000-4000-8000-000000000003","ref":{"kind":"personal","id":"d0000000-0000-4000-8000-000000000001"},"baseVersion":1,"value":{"alias":"Studio Mac"}}}
{"id":5,"result":{"conflict":{"current":{"ref":{"kind":"personal","id":"d0000000-0000-4000-8000-000000000001"},"version":2,"deleted":true,"value":{"alias":"Workshop Mac","tags":["lab"],"pinned":true}},"proposed":{"scope":{"serverID":"0123456789abcdef0123456789abcdef","accountID":"a0000000-0000-4000-8000-000000000001"},"mutationID":"b0000000-0000-4000-8000-000000000003","ref":{"kind":"personal","id":"d0000000-0000-4000-8000-000000000001"},"baseVersion":1,"value":{"alias":"Studio Mac"}}}}}
```

- A `value` object replaces the complete metadata value. Use the last observed version, or `baseVersion: 0` to create a previously unseen reference. `delete: true` requires a positive version and no value. Tombstones retain the previous metadata for explicit recovery. Restore with a value based on the tombstone version.
- Assign each new edit a UUIDv4 `mutationID`. Retry the same payload and mutation ID after a transport failure. A committed edit and its receipt are atomic. The original receipt is returned on replay, even after the reference changes again. Reusing a committed mutation ID with changed contents fails. Bridge request IDs and fresh HTTP signature nonces are independent of mutation IDs.
- When the server version differs, `conflict.current` and `conflict.proposed` are returned together without writing either value. A current version of zero represents absence. Keep the local draft and its base value until the user chooses a resolution. For **overwrite**, resubmit the proposed value or delete using `current.version` and a new mutation ID. For **merge**, assemble the chosen full value and submit it the same way. In the example, sending the alias `Studio Mac` with the current tags and pin against version 2 restores the entry with the merged metadata. For **discard**, drop the pending edit and use the current server entry. A second collision returns another conflict and requires another decision.
- The kernel does not grant or change connection permissions through these operations. The existing directory, device rename, local records and pairing flows remain available.

## Migration and rollback

Migration `019_personal_address_book.sql` is owned by RWP-24. It creates two empty account-owned tables and the incremental index. It performs no backfill or modification of existing devices, wake registration, or directory revisions. Tombstones and committed receipts are kept for the lifetime of the account, so stale offline clients can reconstruct the current book and retry writes. This stores one receipt per successful mutation.

Before deploying, retain the migration-18 SQLite snapshot and the matching existing service configuration and master key. Opening an existing database with the new server also creates the standard pre-migration snapshot. The previous server binary rejects schema 19. To roll back, stop the service, preserve the upgraded database and any sidecar files together, and restore the pre-migration snapshot under the previous binary using the matching configuration and master key. The snapshot omits every write after the upgrade. Coordinate invalidation of affected clients' address-book cache and pending submissions before re-enabling synchronization from a restored snapshot, then rebuild from zero and reapply any recovered draft against newly pulled state.
