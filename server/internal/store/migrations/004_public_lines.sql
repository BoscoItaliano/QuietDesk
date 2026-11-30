ALTER TABLE hs_instances ADD COLUMN management_url TEXT;
ALTER TABLE hs_instances ADD COLUMN policy_hash TEXT;
CREATE UNIQUE INDEX hs_effective_management_url ON hs_instances (coalesce(management_url, control_url));

ALTER TABLE device_nodes ADD COLUMN account_id TEXT;
ALTER TABLE device_nodes ADD COLUMN hs_instance_id TEXT;
UPDATE device_nodes SET verified=0 WHERE line_id='platform';

CREATE TABLE hs_cleanup (
    instance_id TEXT NOT NULL REFERENCES hs_instances(id),
    user_id TEXT NOT NULL,
    user_name TEXT NOT NULL,
    hostname TEXT NOT NULL DEFAULT '',
    account_id TEXT NOT NULL,
    device_uuid TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (instance_id, user_id, hostname)
);

CREATE TABLE hs_issued_keys (
    instance_id TEXT NOT NULL REFERENCES hs_instances(id),
    key_id TEXT NOT NULL,
    device_uuid TEXT NOT NULL,
    account_id TEXT NOT NULL,
    expires_at INTEGER NOT NULL,
    revoke INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (instance_id, key_id)
);
CREATE INDEX hs_issued_key_device ON hs_issued_keys (device_uuid, account_id);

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

CREATE TRIGGER hs_cleanup_user_delete AFTER DELETE ON account_hs BEGIN
    INSERT OR IGNORE INTO hs_cleanup (instance_id,user_id,user_name,account_id)
        VALUES (OLD.instance_id,OLD.hs_user_id,OLD.hs_user_name,OLD.account_id);
    UPDATE hs_issued_keys SET revoke=1 WHERE account_id=OLD.account_id AND instance_id=OLD.instance_id;
END;
