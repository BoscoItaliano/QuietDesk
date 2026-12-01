DROP TRIGGER IF EXISTS hs_cleanup_device_change;
DROP TRIGGER IF EXISTS hs_cleanup_device_delete;
DROP TRIGGER IF EXISTS hs_migration_account_delete;

CREATE TABLE account_hs_new (
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    instance_id TEXT NOT NULL REFERENCES hs_instances(id),
    hs_user_id TEXT NOT NULL,
    hs_user_name TEXT NOT NULL,
    PRIMARY KEY (account_id, instance_id),
    UNIQUE (instance_id, hs_user_id),
    UNIQUE (instance_id, hs_user_name)
);

INSERT INTO account_hs_new (account_id, instance_id, hs_user_id, hs_user_name)
    SELECT account_id, instance_id, hs_user_id, hs_user_name FROM account_hs;

DROP TABLE account_hs;
ALTER TABLE account_hs_new RENAME TO account_hs;

CREATE INDEX account_hs_instance ON account_hs (instance_id);
CREATE INDEX account_hs_account ON account_hs (account_id);

CREATE TRIGGER hs_cleanup_device_change AFTER UPDATE OF status, account_id ON devices
WHEN OLD.account_id != NEW.account_id OR (OLD.status='active' AND NEW.status='revoked')
BEGIN
    INSERT OR IGNORE INTO hs_cleanup (instance_id,user_id,user_name,hostname,account_id,device_uuid)
        SELECT instance_id,hs_user_id,hs_user_name,'qd-' || OLD.nid,OLD.account_id,OLD.uuid FROM account_hs WHERE account_id=OLD.account_id;
    UPDATE hs_issued_keys SET revoke=1 WHERE device_uuid=OLD.uuid AND account_id=OLD.account_id;
    DELETE FROM device_nodes WHERE device_uuid=OLD.uuid;
END;

CREATE TRIGGER hs_cleanup_device_delete BEFORE DELETE ON devices BEGIN
    INSERT OR IGNORE INTO hs_cleanup (instance_id,user_id,user_name,hostname,account_id,device_uuid)
        SELECT instance_id,hs_user_id,hs_user_name,'qd-' || OLD.nid,OLD.account_id,OLD.uuid FROM account_hs WHERE account_id=OLD.account_id;
    UPDATE hs_issued_keys SET revoke=1 WHERE device_uuid=OLD.uuid AND account_id=OLD.account_id;
END;

CREATE TRIGGER hs_migration_account_delete BEFORE DELETE ON accounts BEGIN
    DELETE FROM account_hs WHERE account_id=OLD.id;
END;

CREATE TRIGGER hs_cleanup_user_delete AFTER DELETE ON account_hs BEGIN
    INSERT OR IGNORE INTO hs_cleanup (instance_id,user_id,user_name,account_id)
        VALUES (OLD.instance_id,OLD.hs_user_id,OLD.hs_user_name,OLD.account_id);
    UPDATE hs_issued_keys SET revoke=1 WHERE account_id=OLD.account_id AND instance_id=OLD.instance_id;
END;

CREATE TRIGGER hs_migration_assignment_delete BEFORE DELETE ON account_hs BEGIN
    INSERT OR IGNORE INTO hs_cleanup (instance_id,user_id,user_name,account_id)
        SELECT source_id,source_user_id,user_name,account_id FROM hs_migrations
            WHERE account_id=OLD.account_id AND (source_id=OLD.instance_id OR target_id=OLD.instance_id)
        UNION ALL
        SELECT target_id,target_user_id,user_name,account_id FROM hs_migrations
            WHERE account_id=OLD.account_id AND (source_id=OLD.instance_id OR target_id=OLD.instance_id);
    UPDATE hs_issued_keys SET revoke=1 WHERE account_id=OLD.account_id AND (
        instance_id=OLD.instance_id
        OR instance_id IN (SELECT source_id FROM hs_migrations WHERE account_id=OLD.account_id AND target_id=OLD.instance_id)
    );
    DELETE FROM hs_migrations WHERE account_id=OLD.account_id AND (source_id=OLD.instance_id OR target_id=OLD.instance_id);
END;
