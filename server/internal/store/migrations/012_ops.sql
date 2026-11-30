ALTER TABLE hs_instances ADD COLUMN drain INTEGER NOT NULL DEFAULT 0 CHECK (drain IN (0,1));

CREATE TABLE hs_migrations (
    account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    source_id TEXT NOT NULL REFERENCES hs_instances(id),
    target_id TEXT NOT NULL REFERENCES hs_instances(id),
    source_user_id TEXT NOT NULL,
    target_user_id TEXT NOT NULL,
    user_name TEXT NOT NULL,
    started_at INTEGER NOT NULL,
    deadline INTEGER NOT NULL,
    active INTEGER NOT NULL DEFAULT 0 CHECK (active IN (0,1)),
    CHECK (source_id<>target_id)
);
CREATE INDEX hs_migrations_source ON hs_migrations(source_id);
CREATE INDEX hs_migrations_target ON hs_migrations(target_id,active);

CREATE TABLE hs_migration_nodes (
    account_id TEXT NOT NULL REFERENCES hs_migrations(account_id) ON DELETE CASCADE,
    device_uuid TEXT NOT NULL,
    device_epoch INTEGER NOT NULL,
    hostname TEXT NOT NULL,
    node_id TEXT NOT NULL,
    state INTEGER NOT NULL DEFAULT 0 CHECK (state IN (0,1,2)),
    PRIMARY KEY (account_id, device_uuid)
);

CREATE TABLE hs_migration_batches (
    id INTEGER PRIMARY KEY,
    source_id TEXT NOT NULL,
    target_id TEXT NOT NULL,
    started_at INTEGER NOT NULL,
    finished_at INTEGER,
    CHECK (source_id<>target_id)
);
CREATE UNIQUE INDEX hs_migration_batch_active ON hs_migration_batches(source_id) WHERE finished_at IS NULL;
CREATE TABLE hs_migration_batch_accounts (
    batch_id INTEGER NOT NULL REFERENCES hs_migration_batches(id) ON DELETE CASCADE,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    outcome TEXT CHECK (outcome IN ('moved','partial','failed')),
    PRIMARY KEY (batch_id,account_id)
);

ALTER TABLE invites ADD COLUMN exhausted_at INTEGER;

CREATE TABLE ops_retention_status (
    kind TEXT PRIMARY KEY,
    ran_at INTEGER NOT NULL,
    removed INTEGER NOT NULL,
    success INTEGER NOT NULL CHECK (success IN (0,1))
);

CREATE TRIGGER hs_migration_account_delete BEFORE DELETE ON accounts BEGIN
    DELETE FROM account_hs WHERE account_id=OLD.id;
END;

CREATE TRIGGER hs_migration_assignment_delete BEFORE DELETE ON account_hs BEGIN
    INSERT OR IGNORE INTO hs_cleanup (instance_id,user_id,user_name,account_id)
        SELECT source_id,source_user_id,user_name,account_id FROM hs_migrations WHERE account_id=OLD.account_id
        UNION ALL
        SELECT target_id,target_user_id,user_name,account_id FROM hs_migrations WHERE account_id=OLD.account_id;
    UPDATE hs_issued_keys SET revoke=1 WHERE account_id=OLD.account_id;
    DELETE FROM hs_migrations WHERE account_id=OLD.account_id;
END;

CREATE TRIGGER hs_migration_device_revoke AFTER UPDATE OF status,account_id ON devices
WHEN OLD.account_id<>NEW.account_id OR (OLD.status='active' AND NEW.status='revoked')
BEGIN
    INSERT OR IGNORE INTO hs_cleanup (instance_id,user_id,user_name,hostname,account_id,device_uuid)
        SELECT m.source_id,m.source_user_id,m.user_name,n.hostname,m.account_id,n.device_uuid
        FROM hs_migrations m JOIN hs_migration_nodes n ON n.account_id=m.account_id
        WHERE m.account_id=OLD.account_id AND n.device_uuid=OLD.uuid;
    UPDATE hs_migration_nodes SET state=2 WHERE account_id=OLD.account_id AND device_uuid=OLD.uuid;
END;

CREATE TRIGGER hs_migration_device_delete BEFORE DELETE ON devices BEGIN
    INSERT OR IGNORE INTO hs_cleanup (instance_id,user_id,user_name,hostname,account_id,device_uuid)
        SELECT m.source_id,m.source_user_id,m.user_name,n.hostname,m.account_id,n.device_uuid
        FROM hs_migrations m JOIN hs_migration_nodes n ON n.account_id=m.account_id
        WHERE m.account_id=OLD.account_id AND n.device_uuid=OLD.uuid;
    UPDATE hs_migration_nodes SET state=2 WHERE account_id=OLD.account_id AND device_uuid=OLD.uuid;
END;
