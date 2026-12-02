-- The previous format did not record the account that opened each short-lived route.
DELETE FROM browser_host_sessions;

CREATE TRIGGER browser_host_device_changed
AFTER UPDATE OF account_id, status ON devices
WHEN OLD.account_id <> NEW.account_id OR OLD.status <> NEW.status
BEGIN
    DELETE FROM browser_host_sessions WHERE device_uuid = OLD.uuid;
END;

CREATE TRIGGER browser_host_account_inactive
AFTER UPDATE OF status ON accounts
WHEN OLD.status = 'active' AND NEW.status <> 'active'
BEGIN
    DELETE FROM browser_host_sessions WHERE device_uuid IN
        (SELECT uuid FROM devices WHERE account_id = OLD.id);
END;
