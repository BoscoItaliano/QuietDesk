CREATE TABLE scim_resources (
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    kind TEXT NOT NULL CHECK (kind IN ('Users','Groups')),
    id TEXT NOT NULL,
    external_id TEXT NOT NULL,
    name TEXT NOT NULL,
    active INTEGER NOT NULL,
    members TEXT NOT NULL DEFAULT '[]',
    deleted INTEGER NOT NULL DEFAULT 0,
    revision INTEGER NOT NULL DEFAULT 1,
    issuer TEXT NOT NULL,
    client_id TEXT NOT NULL,
    account_id TEXT REFERENCES accounts(id) ON DELETE SET NULL,
    PRIMARY KEY (organization_id, kind, id),
    UNIQUE (organization_id, kind, external_id),
    UNIQUE (organization_id, kind, account_id)
);

CREATE UNIQUE INDEX scim_users_name ON scim_resources(organization_id, name COLLATE NOCASE)
WHERE kind='Users' AND deleted=0;

CREATE TRIGGER scim_prevent_disabled_rejoin BEFORE INSERT ON organization_members
WHEN EXISTS (SELECT 1 FROM scim_resources WHERE organization_id=NEW.organization_id
    AND account_id=NEW.account_id AND active=0)
BEGIN
    SELECT RAISE(ABORT, 'disabled organization membership');
END;

CREATE TRIGGER scim_protect_admin_role BEFORE UPDATE OF role ON organization_members
WHEN NEW.role='admin' AND EXISTS (SELECT 1 FROM scim_resources
    WHERE organization_id=NEW.organization_id AND account_id=NEW.account_id)
BEGIN
    SELECT RAISE(ABORT, 'directory managed organization membership');
END;

CREATE TRIGGER scim_protect_org_owner BEFORE UPDATE OF owner_id ON organizations
WHEN EXISTS (SELECT 1 FROM scim_resources WHERE organization_id=NEW.id AND account_id=NEW.owner_id)
BEGIN
    SELECT RAISE(ABORT, 'directory managed organization membership');
END;
