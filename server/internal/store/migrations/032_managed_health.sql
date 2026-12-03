CREATE TABLE organization_machine_health (
    machine_id TEXT PRIMARY KEY REFERENCES organization_machines(machine_id) ON DELETE CASCADE,
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    epoch TEXT NOT NULL,
    enabled_after_audit_id INTEGER NOT NULL,
    quiet_until INTEGER NOT NULL DEFAULT 0,
    received_at INTEGER NOT NULL DEFAULT 0,
    collected_at INTEGER NOT NULL DEFAULT 0,
    inventory TEXT NOT NULL DEFAULT '',
    inventory_hash TEXT NOT NULL DEFAULT '',
    disk_free INTEGER,
    disk_state TEXT NOT NULL DEFAULT 'unknown',
    notified_pressure INTEGER NOT NULL DEFAULT 0,
    service_online INTEGER NOT NULL DEFAULT 0
);

CREATE INDEX organization_health_retention ON organization_machine_health(received_at) WHERE received_at>0;

CREATE INDEX organization_health_alert_window ON audit(organization_id,at)
    WHERE action IN ('organization.health.disk-pressure','organization.health.disk-recovered');

CREATE INDEX organization_health_presence_window ON audit(organization_id,at)
    WHERE action IN ('organization.health.agent-online','organization.health.agent-offline');

CREATE TRIGGER organization_health_notice AFTER INSERT ON audit
WHEN NEW.action IN ('organization.health.disk-pressure','organization.health.disk-recovered',
    'organization.health.agent-online','organization.health.agent-offline')
BEGIN
    INSERT INTO organization_notice_delivery(audit_id,account_id)
    SELECT NEW.id,s.account_id FROM organization_notice_subscriptions s
    JOIN organizations o ON o.id=s.organization_id
    JOIN organization_members m ON m.organization_id=o.id AND m.account_id=s.account_id
    JOIN accounts a ON a.id=m.account_id AND a.status='active' AND a.email_verified=1 AND a.email<>''
    WHERE s.organization_id=NEW.organization_id AND (o.owner_id=s.account_id OR m.role='admin');

    INSERT INTO organization_webhook_deliveries(destination,audit_id,due_at)
    SELECT id,NEW.id,NEW.at FROM organization_webhooks
    WHERE organization_id=NEW.organization_id AND scope='audit:export' AND revoked_at IS NULL;
END;

CREATE TRIGGER organization_health_revoke AFTER DELETE ON organization_machine_health
BEGIN
    DELETE FROM organization_notice_delivery WHERE audit_id IN (
        SELECT id FROM audit WHERE organization_id=OLD.organization_id AND organization_resource=OLD.machine_id
        AND action IN ('organization.health.disk-pressure','organization.health.disk-recovered',
            'organization.health.agent-online','organization.health.agent-offline'));
    UPDATE organization_webhook_deliveries SET state='cancelled',lease=NULL,lease_until=0
    WHERE state IN ('pending','dead') AND audit_id IN (
        SELECT id FROM audit WHERE organization_id=OLD.organization_id AND organization_resource=OLD.machine_id
        AND action IN ('organization.health.disk-pressure','organization.health.disk-recovered',
            'organization.health.agent-online','organization.health.agent-offline'));
END;

CREATE TRIGGER organization_health_account_inactive AFTER UPDATE OF status ON accounts
WHEN OLD.status='active' AND NEW.status<>'active'
BEGIN
    DELETE FROM organization_machine_health WHERE machine_id IN (
        SELECT machine_id FROM organization_machines WHERE custodian_id=OLD.id);
END;
