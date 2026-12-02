ALTER TABLE organizations ADD COLUMN policy_revision INTEGER NOT NULL DEFAULT 0;

CREATE TABLE organization_policy_versions (
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    group_id TEXT,
    machine_id TEXT REFERENCES organization_machines(machine_id) ON DELETE CASCADE,
    deny_control INTEGER NOT NULL CHECK (deny_control IN (0,1)),
    watermark INTEGER NOT NULL CHECK (watermark IN (0,1)),
    PRIMARY KEY (organization_id, version),
    FOREIGN KEY (organization_id, group_id) REFERENCES organization_groups(organization_id, id) ON DELETE CASCADE,
    CHECK (group_id IS NULL OR machine_id IS NULL)
);
CREATE INDEX organization_policy_group ON organization_policy_versions(organization_id,group_id,version DESC);
CREATE INDEX organization_policy_machine ON organization_policy_versions(machine_id,version DESC);
