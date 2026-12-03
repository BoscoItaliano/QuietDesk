CREATE TABLE organization_delegations (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    group_id TEXT NOT NULL,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    device_uuid TEXT NOT NULL REFERENCES devices(uuid) ON DELETE CASCADE,
    device_key BLOB NOT NULL,
    source_prefix TEXT NOT NULL,
    starts_at INTEGER NOT NULL,
    ends_at INTEGER NOT NULL CHECK (ends_at > starts_at),
    revoked_at INTEGER,
    FOREIGN KEY (organization_id, group_id) REFERENCES organization_groups(organization_id, id) ON DELETE CASCADE
);
CREATE INDEX organization_delegations_subject ON organization_delegations(account_id, organization_id, device_uuid);
CREATE INDEX organization_delegations_tenant ON organization_delegations(organization_id, id);

CREATE TABLE organization_access_requests (
    id TEXT PRIMARY KEY,
    delegation_id TEXT NOT NULL REFERENCES organization_delegations(id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL REFERENCES managed_machines(id) ON DELETE CASCADE,
    machine_version INTEGER NOT NULL,
    org_revision INTEGER NOT NULL,
    policy_revision INTEGER NOT NULL,
    action TEXT NOT NULL CHECK (action='desktop'),
    expires_at INTEGER NOT NULL,
    reviewed_by TEXT REFERENCES accounts(id) ON DELETE SET NULL,
    state TEXT NOT NULL CHECK (state IN ('pending','approved','rejected','revoked')),
    used_at INTEGER
);
CREATE INDEX organization_access_requests_expiry ON organization_access_requests(expires_at);
CREATE INDEX organization_access_requests_delegation ON organization_access_requests(delegation_id, id);
ALTER TABLE organization_grants ADD COLUMN access_request_id TEXT REFERENCES organization_access_requests(id) ON DELETE CASCADE;
CREATE UNIQUE INDEX organization_grants_access_request ON organization_grants(access_request_id)
    WHERE access_request_id IS NOT NULL;

CREATE TRIGGER organization_delegation_device_revoked AFTER UPDATE OF account_id,status,sign_pub ON devices
WHEN OLD.account_id <> NEW.account_id OR NEW.status <> 'active' OR OLD.sign_pub <> NEW.sign_pub
BEGIN
    UPDATE organization_delegations SET revoked_at=unixepoch() WHERE device_uuid=OLD.uuid AND revoked_at IS NULL;
END;

CREATE TRIGGER organization_delegation_account_disabled AFTER UPDATE OF status ON accounts
WHEN OLD.status='active' AND NEW.status<>'active'
BEGIN
    UPDATE organization_delegations SET revoked_at=unixepoch() WHERE account_id=OLD.id AND revoked_at IS NULL;
END;
