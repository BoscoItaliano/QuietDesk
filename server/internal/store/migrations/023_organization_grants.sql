CREATE TABLE organization_grants (
    id TEXT PRIMARY KEY,
    token_hash BLOB NOT NULL UNIQUE,
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL REFERENCES managed_machines(id) ON DELETE CASCADE,
    audience TEXT NOT NULL,
    subject_account TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    subject_device TEXT NOT NULL,
    action TEXT NOT NULL CHECK (action='desktop'),
    revision INTEGER NOT NULL,
    machine_version INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    claimed_at INTEGER,
    revoked_at INTEGER
);
CREATE INDEX organization_grants_expiry ON organization_grants(expires_at);
CREATE INDEX organization_grants_org ON organization_grants(organization_id);
CREATE INDEX organization_grants_machine ON organization_grants(machine_id);
CREATE INDEX organization_grants_subject ON organization_grants(subject_account);
CREATE INDEX organization_grants_subject_device ON organization_grants(subject_device);

CREATE TRIGGER organization_grant_subject_changed
AFTER UPDATE OF account_id, status ON devices
WHEN OLD.account_id <> NEW.account_id OR (OLD.status='active' AND NEW.status <> 'active')
BEGIN
    UPDATE organization_grants SET revoked_at=unixepoch()
    WHERE subject_device=OLD.uuid AND revoked_at IS NULL;
END;

CREATE TRIGGER organization_grant_subject_deleted
AFTER DELETE ON devices
BEGIN
    UPDATE organization_grants SET revoked_at=unixepoch()
    WHERE subject_device=OLD.uuid AND revoked_at IS NULL;
END;
