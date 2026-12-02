CREATE TABLE managed_machines (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    sign_pub BLOB NOT NULL UNIQUE,
    state TEXT NOT NULL,
    version INTEGER NOT NULL DEFAULT 1,
    device_uuid TEXT REFERENCES devices(uuid),
    expires_at INTEGER NOT NULL DEFAULT 0,
    last_role TEXT NOT NULL DEFAULT '',
    last_seen_at INTEGER NOT NULL DEFAULT 0,
    online_until INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX managed_machines_account ON managed_machines(account_id);
CREATE UNIQUE INDEX managed_machines_bound ON managed_machines(device_uuid) WHERE state='bound';
CREATE UNIQUE INDEX managed_machines_proposal ON managed_machines(device_uuid) WHERE state IN ('pending','proved');
CREATE INDEX managed_machines_expiry ON managed_machines(online_until) WHERE online_until>0;

CREATE TRIGGER managed_machines_device_changed
AFTER UPDATE OF account_id, status ON devices
WHEN OLD.account_id<>NEW.account_id OR OLD.status<>NEW.status
BEGIN
    UPDATE managed_machines
    SET state='detached', version=version+1, device_uuid=NULL, expires_at=0,
        last_role='', last_seen_at=0, online_until=0
    WHERE device_uuid=OLD.uuid;
END;

CREATE TRIGGER managed_machines_device_deleted
BEFORE DELETE ON devices
BEGIN
    UPDATE managed_machines
    SET state='detached', version=version+1, device_uuid=NULL, expires_at=0,
        last_role='', last_seen_at=0, online_until=0
    WHERE device_uuid=OLD.uuid;
END;

CREATE TRIGGER managed_machines_account_inactive
AFTER UPDATE OF status ON accounts
WHEN OLD.status='active' AND NEW.status<>'active'
BEGIN
    UPDATE managed_machines SET online_until=0 WHERE account_id=OLD.id AND online_until>0;
END;
