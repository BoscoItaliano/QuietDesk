CREATE TABLE organization_integration_keys (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL REFERENCES organization_machines(machine_id) ON DELETE CASCADE,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    token_hash BLOB NOT NULL UNIQUE,
    scopes INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    revoked_at INTEGER
);
CREATE INDEX organization_integration_keys_tenant ON organization_integration_keys(organization_id,expires_at);
CREATE INDEX organization_integration_keys_expiry ON organization_integration_keys(expires_at);
CREATE INDEX organization_integration_keys_machine ON organization_integration_keys(machine_id);

CREATE TABLE organization_integration_requests (
    id TEXT PRIMARY KEY,
    key_id TEXT NOT NULL REFERENCES organization_integration_keys(id) ON DELETE CASCADE,
    mutation TEXT NOT NULL,
    reason TEXT NOT NULL CHECK(reason IN ('connectivity','guided-review')),
    state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','approved','rejected','revoked')),
    UNIQUE(key_id,mutation)
);

CREATE TRIGGER organization_integration_member_removed AFTER DELETE ON organization_members
BEGIN
    UPDATE organization_integration_keys SET revoked_at=unixepoch()
    WHERE organization_id=OLD.organization_id AND account_id=OLD.account_id AND revoked_at IS NULL;
END;
CREATE TRIGGER organization_integration_role_lost AFTER UPDATE OF role ON organization_members
WHEN OLD.role='admin' AND NEW.role='member'
    AND NEW.account_id<>(SELECT owner_id FROM organizations WHERE id=NEW.organization_id)
BEGIN
    UPDATE organization_integration_keys SET revoked_at=unixepoch()
    WHERE organization_id=NEW.organization_id AND account_id=NEW.account_id AND revoked_at IS NULL;
END;
CREATE TRIGGER organization_integration_account_disabled AFTER UPDATE OF status ON accounts
WHEN OLD.status='active' AND NEW.status<>'active'
BEGIN
    UPDATE organization_integration_keys SET revoked_at=unixepoch()
    WHERE account_id=NEW.id AND revoked_at IS NULL;
END;
