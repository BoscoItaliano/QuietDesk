ALTER TABLE accounts ADD COLUMN device_approval_required INTEGER NOT NULL DEFAULT 0 CHECK (device_approval_required IN (0,1));
ALTER TABLE accounts ADD COLUMN new_device_mail INTEGER NOT NULL DEFAULT 1 CHECK (new_device_mail IN (0,1));

CREATE TABLE device_approvals (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    auth_generation INTEGER NOT NULL,
    device_uuid TEXT NOT NULL,
    device_json TEXT NOT NULL,
    sign_pub BLOB NOT NULL,
    poll_token_hash BLOB NOT NULL UNIQUE,
    ip TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','approved','denied')),
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    UNIQUE (account_id, device_uuid),
    CHECK (expires_at > created_at)
);
CREATE INDEX device_approvals_owner_status ON device_approvals(account_id,status,expires_at);
CREATE INDEX device_approvals_expiry ON device_approvals(expires_at);
