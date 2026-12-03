ALTER TABLE organizations ADD COLUMN desktop_passkey_enabled INTEGER NOT NULL DEFAULT 0
    CHECK (desktop_passkey_enabled IN (0,1));

CREATE TABLE account_passkeys (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    rp_id TEXT NOT NULL,
    credential_id BLOB NOT NULL,
    credential_json TEXT NOT NULL,
    label TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    UNIQUE (rp_id, credential_id)
);
CREATE INDEX account_passkeys_owner ON account_passkeys (account_id, rp_id);

CREATE TABLE web_passkey_challenges (
    session_hash BLOB PRIMARY KEY REFERENCES web_sessions(id_hash) ON DELETE CASCADE,
    id TEXT NOT NULL,
    data_json TEXT NOT NULL
);

CREATE TRIGGER invalidate_disabled_passkey_challenges AFTER UPDATE OF status ON accounts
WHEN OLD.status = 'active' AND NEW.status <> 'active'
BEGIN
    DELETE FROM web_passkey_challenges WHERE session_hash IN
        (SELECT id_hash FROM web_sessions WHERE account_id=NEW.id);
    DELETE FROM settings WHERE key GLOB 'organization.desktop-proof:*'
        AND json_extract(value_json,'$.Account')=NEW.id
        AND json_extract(value_json,'$.Passkey') IS NOT NULL;
END;
