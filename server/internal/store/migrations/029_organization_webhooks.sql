CREATE TABLE organization_webhooks (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    scope TEXT NOT NULL CHECK(scope IN ('audit:export','helpdesk:signal')),
    endpoint TEXT NOT NULL,
    key_id TEXT NOT NULL,
    signing_key BLOB,
    revoked_at INTEGER
);
CREATE INDEX organization_webhooks_active ON organization_webhooks(organization_id) WHERE revoked_at IS NULL;
CREATE INDEX organization_webhooks_account ON organization_webhooks(account_id);

CREATE TABLE organization_webhook_deliveries (
    destination TEXT NOT NULL REFERENCES organization_webhooks(id) ON DELETE CASCADE,
    audit_id INTEGER NOT NULL REFERENCES audit(id) ON DELETE CASCADE,
    state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','delivered','dead','cancelled')),
    attempts INTEGER NOT NULL DEFAULT 0,
    replays INTEGER NOT NULL DEFAULT 0,
    due_at INTEGER NOT NULL,
    lease TEXT,
    lease_until INTEGER NOT NULL DEFAULT 0,
    http_status INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(destination,audit_id)
);
CREATE INDEX organization_webhook_due ON organization_webhook_deliveries(due_at,audit_id,destination)
    WHERE state='pending';
CREATE INDEX organization_webhook_audit ON organization_webhook_deliveries(audit_id);

CREATE TRIGGER organization_webhook_enqueue AFTER INSERT ON audit
WHEN NEW.organization_id IS NOT NULL
BEGIN
    INSERT INTO organization_webhook_deliveries(destination,audit_id,due_at)
    SELECT w.id,NEW.id,NEW.at FROM organization_webhooks w
    WHERE w.organization_id=NEW.organization_id AND w.revoked_at IS NULL AND (
        (w.scope='helpdesk:signal' AND NEW.action='helpdesk.create' AND NEW.outcome='ok') OR
        (w.scope='audit:export' AND NEW.action IN (
            'organization.create','organization.accept','organization.leave','organization.rename',
            'organization.create-group','organization.rename-group','organization.delete-group','organization.move-machine',
            'organization.issue-invite','organization.revoke-invite','organization.remove-member','organization.set-role',
            'organization.transfer','organization.assign-machine','organization.release-machine','organization.enroll-machine',
            'organization.grant.issued','organization.grant.claimed','organization.grant.revoked',
            'organization.policy.write','organization.device.offline'
        ))
    );
END;

CREATE TRIGGER organization_webhook_cancel AFTER UPDATE OF revoked_at ON organization_webhooks
WHEN NEW.revoked_at IS NOT NULL AND OLD.revoked_at IS NULL
BEGIN
    UPDATE organization_webhook_deliveries SET state='cancelled',lease=NULL,lease_until=0
    WHERE destination=NEW.id AND state='pending';
END;

CREATE TRIGGER organization_webhook_member_removed AFTER DELETE ON organization_members
BEGIN
    UPDATE organization_webhooks SET revoked_at=unixepoch(),signing_key=NULL
    WHERE organization_id=OLD.organization_id AND account_id=OLD.account_id AND revoked_at IS NULL;
END;
CREATE TRIGGER organization_webhook_role_lost AFTER UPDATE OF role ON organization_members
WHEN OLD.role='admin' AND NEW.role='member'
    AND NEW.account_id<>(SELECT owner_id FROM organizations WHERE id=NEW.organization_id)
BEGIN
    UPDATE organization_webhooks SET revoked_at=unixepoch(),signing_key=NULL
    WHERE organization_id=NEW.organization_id AND account_id=NEW.account_id AND revoked_at IS NULL;
END;
CREATE TRIGGER organization_webhook_account_disabled AFTER UPDATE OF status ON accounts
WHEN NEW.status<>'active' AND OLD.status='active'
BEGIN
    UPDATE organization_webhooks SET revoked_at=unixepoch(),signing_key=NULL
    WHERE account_id=NEW.id AND revoked_at IS NULL;
END;
