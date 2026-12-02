CREATE TABLE organization_deployment_invites (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL,
    group_id TEXT NOT NULL,
    custodian_id TEXT NOT NULL,
    token_hash BLOB NOT NULL UNIQUE,
    expires_at INTEGER NOT NULL,
    remaining INTEGER NOT NULL CHECK (remaining >= 0),
    revoked_at INTEGER,
    FOREIGN KEY (organization_id, group_id)
        REFERENCES organization_groups(organization_id, id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, custodian_id)
        REFERENCES organization_members(organization_id, account_id) ON DELETE CASCADE
);
CREATE INDEX organization_deployment_invites_tenant ON organization_deployment_invites(organization_id, id);

CREATE TABLE organization_deployment_receipts (
    invite_id TEXT NOT NULL REFERENCES organization_deployment_invites(id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL REFERENCES managed_machines(id) ON DELETE CASCADE,
    receipt_json TEXT NOT NULL,
    PRIMARY KEY (invite_id, machine_id)
);
