CREATE TABLE organization_update_rollouts (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    group_id TEXT NOT NULL,
    version TEXT NOT NULL,
    sha256 TEXT NOT NULL,
    signer TEXT NOT NULL,
    starts_at INTEGER NOT NULL,
    ends_at INTEGER NOT NULL,
    request_hash TEXT NOT NULL,
    wave INTEGER NOT NULL DEFAULT 0,
    state TEXT NOT NULL DEFAULT 'active' CHECK(state IN ('active','stopped','finished','expired'))
);
CREATE UNIQUE INDEX organization_update_active ON organization_update_rollouts(organization_id) WHERE state='active';
CREATE INDEX organization_update_history ON organization_update_rollouts(organization_id,starts_at DESC,id DESC);

CREATE TABLE organization_update_targets (
    rollout_id TEXT NOT NULL REFERENCES organization_update_rollouts(id) ON DELETE CASCADE,
    machine_id TEXT NOT NULL,
    binding INTEGER NOT NULL,
    wave INTEGER NOT NULL,
    name TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'queued' CHECK(state IN ('queued','ready','running','succeeded','failed')),
    PRIMARY KEY(rollout_id,machine_id)
);
CREATE INDEX organization_update_target_history ON organization_update_targets(machine_id,state);

CREATE TRIGGER organization_update_unassigned AFTER DELETE ON organization_machines
BEGIN
    UPDATE organization_update_rollouts SET state='stopped' WHERE organization_id=OLD.organization_id AND state='active'
    AND id IN (SELECT rollout_id FROM organization_update_targets WHERE machine_id=OLD.machine_id AND state<>'succeeded');
END;

CREATE TRIGGER organization_update_group_changed AFTER UPDATE OF group_id ON organization_machines
WHEN NEW.group_id IS NOT OLD.group_id
BEGIN
    UPDATE organization_update_rollouts SET state='stopped' WHERE organization_id=OLD.organization_id AND state='active'
    AND id IN (SELECT rollout_id FROM organization_update_targets WHERE machine_id=OLD.machine_id AND state<>'succeeded');
END;

CREATE VIEW organization_update_eligible AS
SELECT m.id, m.version AS binding, d.name, r.organization_id, r.group_id, g.name AS group_name
FROM organization_machines r
JOIN managed_machines m ON m.id=r.machine_id AND m.state='bound' AND m.account_id=r.custodian_id
JOIN devices d ON d.uuid=m.device_uuid AND d.status='active' AND d.platform='windows'
JOIN accounts a ON a.id=m.account_id AND a.status='active'
JOIN organization_groups g ON g.id=r.group_id AND g.organization_id=r.organization_id
WHERE EXISTS(SELECT 1 FROM organization_deployment_receipts p
    JOIN organization_deployment_invites i ON i.id=p.invite_id
    WHERE p.machine_id=m.id AND i.organization_id=r.organization_id
    AND json_extract(p.receipt_json,'$.machineVersion')=m.version);
