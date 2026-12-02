CREATE TABLE assist_invites (
    id TEXT PRIMARY KEY,
    code_digest BLOB NOT NULL UNIQUE,
    issued_by_guest INTEGER NOT NULL,
    guest_digest BLOB UNIQUE,
    technician_device TEXT NOT NULL DEFAULT '',
    technician_account TEXT NOT NULL DEFAULT '',
    technician_epoch INTEGER NOT NULL DEFAULT 0,
    technician_name TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL,
    reason TEXT NOT NULL DEFAULT '',
    expires_at INTEGER NOT NULL,
    closed_at INTEGER
);
CREATE INDEX assist_invites_live ON assist_invites(expires_at) WHERE closed_at IS NULL;
CREATE INDEX assist_invites_technician ON assist_invites(technician_account,expires_at) WHERE closed_at IS NULL;
CREATE INDEX assist_invites_retention ON assist_invites(closed_at);

CREATE TABLE assist_sessions (
    invite TEXT PRIMARY KEY REFERENCES assist_invites(id) ON DELETE CASCADE,
    id TEXT NOT NULL UNIQUE,
    permission TEXT NOT NULL,
    handoff BLOB
);
