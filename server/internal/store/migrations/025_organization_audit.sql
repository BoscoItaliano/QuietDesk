ALTER TABLE audit ADD COLUMN organization_id TEXT;
ALTER TABLE audit ADD COLUMN outcome TEXT;
ALTER TABLE audit ADD COLUMN correlation_id TEXT;
ALTER TABLE audit ADD COLUMN organization_resource TEXT;

UPDATE audit SET organization_id=target, outcome='ok', correlation_id='audit:'||id,
    organization_resource=COALESCE(json_extract(detail_json,'$.resourceId'),target)
WHERE action IN ('organization.create','organization.accept','organization.leave','organization.rename',
    'organization.create-group','organization.rename-group','organization.delete-group','organization.move-machine',
    'organization.issue-invite','organization.revoke-invite','organization.remove-member','organization.set-role',
    'organization.transfer','organization.assign-machine','organization.release-machine');

UPDATE audit SET organization_id=json_extract(detail_json,'$.organizationId'), outcome='ok',
    correlation_id=CASE WHEN action LIKE 'organization.grant.%' THEN target ELSE
        COALESCE(json_extract(detail_json,'$.organizationId')||':'||json_extract(detail_json,'$.version'), 'audit:'||id) END,
    organization_resource=COALESCE(json_extract(detail_json,'$.machineId'), target)
WHERE action IN ('organization.grant.issued','organization.grant.claimed','organization.grant.revoked','organization.policy.write');

CREATE INDEX audit_organization_cursor ON audit(organization_id,id DESC) WHERE organization_id IS NOT NULL;

CREATE TABLE organization_management_tokens (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    token_hash BLOB NOT NULL UNIQUE,
    scope TEXT NOT NULL CHECK(scope IN ('audit:read','audit:export')),
    expires_at INTEGER NOT NULL,
    revoked_at INTEGER
);
CREATE INDEX organization_management_tokens_account ON organization_management_tokens(organization_id,account_id,expires_at);
CREATE INDEX organization_management_tokens_expiry ON organization_management_tokens(expires_at);

CREATE TRIGGER organization_management_member_removed AFTER DELETE ON organization_members
BEGIN
    UPDATE organization_management_tokens SET revoked_at=unixepoch()
    WHERE organization_id=OLD.organization_id AND account_id=OLD.account_id AND revoked_at IS NULL;
END;
CREATE TRIGGER organization_management_role_lost AFTER UPDATE OF role ON organization_members
WHEN OLD.role='admin' AND NEW.role='member'
    AND NEW.account_id<>(SELECT owner_id FROM organizations WHERE id=NEW.organization_id)
BEGIN
    UPDATE organization_management_tokens SET revoked_at=unixepoch()
    WHERE organization_id=NEW.organization_id AND account_id=NEW.account_id AND revoked_at IS NULL;
END;
CREATE TRIGGER organization_management_account_disabled AFTER UPDATE OF status ON accounts
WHEN NEW.status<>'active' AND OLD.status='active'
BEGIN
    UPDATE organization_management_tokens SET revoked_at=unixepoch()
    WHERE account_id=NEW.id AND revoked_at IS NULL;
END;

CREATE INDEX audit_organization_grant ON audit(correlation_id,action,actor_id)
    WHERE correlation_id IS NOT NULL;

CREATE TABLE organization_notice_subscriptions (
    organization_id TEXT NOT NULL,
    account_id TEXT NOT NULL,
    PRIMARY KEY(organization_id,account_id),
    FOREIGN KEY(organization_id,account_id)
        REFERENCES organization_members(organization_id,account_id) ON DELETE CASCADE
);

CREATE TABLE organization_notice_delivery (
    audit_id INTEGER NOT NULL REFERENCES audit(id) ON DELETE CASCADE,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    PRIMARY KEY(audit_id,account_id)
);

CREATE TRIGGER organization_notice_enqueue AFTER INSERT ON audit
WHEN NEW.organization_id IS NOT NULL AND NEW.action IN ('organization.grant.claimed','organization.device.offline')
BEGIN
    INSERT INTO organization_notice_delivery(audit_id,account_id)
    SELECT NEW.id,s.account_id FROM organization_notice_subscriptions s
    JOIN organizations o ON o.id=s.organization_id
    JOIN organization_members m ON m.organization_id=s.organization_id AND m.account_id=s.account_id
    JOIN accounts a ON a.id=s.account_id AND a.status='active' AND a.email_verified=1 AND a.email<>''
    WHERE s.organization_id=NEW.organization_id AND (o.owner_id=s.account_id OR m.role='admin');
END;

CREATE TRIGGER organization_notice_unsubscribe AFTER DELETE ON organization_notice_subscriptions
BEGIN
    DELETE FROM organization_notice_delivery WHERE account_id=OLD.account_id AND audit_id IN
        (SELECT id FROM audit WHERE organization_id=OLD.organization_id);
END;
