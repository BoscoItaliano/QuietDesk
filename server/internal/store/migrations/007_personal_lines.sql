CREATE TABLE account_lines (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('headscale','tailscale')),
    name TEXT NOT NULL,
    control_url TEXT NOT NULL,
    enrollment TEXT NOT NULL CHECK (enrollment IN ('managed','shared_key','interactive')),
    secret BLOB,
    secret_expires_at INTEGER,
    priority INTEGER NOT NULL DEFAULT 10,
    enabled INTEGER NOT NULL DEFAULT 1 CHECK (enabled IN (0,1)),
    revision INTEGER NOT NULL DEFAULT 1,
    UNIQUE (account_id, kind),
    CHECK ((enrollment='interactive' AND secret IS NULL) OR (enrollment<>'interactive' AND secret IS NOT NULL)),
    CHECK ((enrollment='shared_key' AND secret_expires_at IS NOT NULL) OR (enrollment<>'shared_key' AND secret_expires_at IS NULL))
);

CREATE TRIGGER account_line_delete AFTER DELETE ON account_lines BEGIN
    DELETE FROM device_nodes WHERE line_id=OLD.id AND account_id=OLD.account_id;
END;
