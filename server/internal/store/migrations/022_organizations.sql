CREATE TABLE organizations (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    owner_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    revision INTEGER NOT NULL DEFAULT 1,
    FOREIGN KEY (id, owner_id) REFERENCES organization_members(organization_id, account_id) DEFERRABLE INITIALLY DEFERRED
);
CREATE INDEX organizations_owner ON organizations(owner_id);

CREATE TABLE organization_members (
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    role TEXT NOT NULL CHECK (role IN ('admin','member')),
    PRIMARY KEY (organization_id, account_id)
);
CREATE INDEX organization_members_account ON organization_members(account_id, organization_id);

CREATE TABLE organization_groups (
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    id TEXT NOT NULL,
    name TEXT NOT NULL,
    PRIMARY KEY (organization_id, id)
);

CREATE TABLE organization_machines (
    machine_id TEXT PRIMARY KEY REFERENCES managed_machines(id) ON DELETE CASCADE,
    organization_id TEXT NOT NULL,
    custodian_id TEXT NOT NULL,
    group_id TEXT,
    FOREIGN KEY (organization_id, custodian_id)
        REFERENCES organization_members(organization_id, account_id) ON DELETE CASCADE,
    FOREIGN KEY (organization_id, group_id)
        REFERENCES organization_groups(organization_id, id)
);
CREATE INDEX organization_machines_tenant ON organization_machines(organization_id, machine_id);
CREATE INDEX organization_machines_custodian ON organization_machines(organization_id, custodian_id);
CREATE INDEX organization_machines_group ON organization_machines(organization_id, group_id);

CREATE TABLE organization_invites (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    token_hash BLOB NOT NULL UNIQUE,
    expires_at INTEGER NOT NULL,
    consumed_at INTEGER,
    revoked_at INTEGER
);
CREATE INDEX organization_invites_tenant ON organization_invites(organization_id, id);

CREATE TABLE organization_receipts (
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    mutation_id TEXT NOT NULL,
    request_hash BLOB NOT NULL,
    result_id TEXT NOT NULL,
    PRIMARY KEY (account_id, mutation_id)
);

CREATE TRIGGER organization_machine_detached AFTER UPDATE OF state, account_id, device_uuid ON managed_machines
WHEN NEW.state <> 'bound' OR NEW.account_id <> OLD.account_id OR NEW.device_uuid IS NOT OLD.device_uuid
BEGIN
    DELETE FROM organization_machines WHERE machine_id=OLD.id;
END;

CREATE TRIGGER organization_member_added AFTER INSERT ON organization_members
BEGIN
    UPDATE organizations SET revision=revision+1 WHERE id=NEW.organization_id;
END;
CREATE TRIGGER organization_member_role_changed AFTER UPDATE OF role ON organization_members
WHEN OLD.role <> NEW.role
BEGIN
    UPDATE organizations SET revision=revision+1 WHERE id=NEW.organization_id;
END;
CREATE TRIGGER organization_member_removed AFTER DELETE ON organization_members
BEGIN
    UPDATE organizations SET revision=revision+1 WHERE id=OLD.organization_id;
END;
CREATE TRIGGER organization_machine_added AFTER INSERT ON organization_machines
BEGIN
    UPDATE organizations SET revision=revision+1 WHERE id=NEW.organization_id;
END;
CREATE TRIGGER organization_machine_group_changed AFTER UPDATE OF group_id ON organization_machines
WHEN OLD.group_id IS NOT NEW.group_id
BEGIN
    UPDATE organizations SET revision=revision+1 WHERE id=NEW.organization_id;
END;
CREATE TRIGGER organization_machine_removed AFTER DELETE ON organization_machines
BEGIN
    UPDATE organizations SET revision=revision+1 WHERE id=OLD.organization_id;
END;
CREATE TRIGGER organization_account_status_changed AFTER UPDATE OF status ON accounts
WHEN OLD.status <> NEW.status
BEGIN
    UPDATE organizations SET revision=revision+1 WHERE id IN
        (SELECT organization_id FROM organization_members WHERE account_id=OLD.id);
END;
