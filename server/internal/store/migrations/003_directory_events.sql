ALTER TABLE accounts ADD COLUMN directory_rev INTEGER NOT NULL DEFAULT 0;
ALTER TABLE devices ADD COLUMN presence_epoch INTEGER NOT NULL DEFAULT 0;

CREATE TRIGGER devices_presence_epoch
AFTER UPDATE OF account_id, status ON devices
WHEN OLD.account_id <> NEW.account_id OR OLD.status <> NEW.status
BEGIN
    UPDATE devices
    SET presence_epoch = OLD.presence_epoch + 1,
        last_seen_at = CASE WHEN OLD.account_id = NEW.account_id THEN last_seen_at END
    WHERE uuid = NEW.uuid;
END;

CREATE TABLE event_watermarks (
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    device_uuid TEXT NOT NULL,
    seq INTEGER NOT NULL,
    PRIMARY KEY (account_id, device_uuid)
);
