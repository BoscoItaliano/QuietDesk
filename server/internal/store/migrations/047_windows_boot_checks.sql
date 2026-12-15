-- One transient liveness challenge per machine. No user session or desktop data.
CREATE TABLE windows_boot_checks (
    machine_id TEXT PRIMARY KEY REFERENCES managed_machines(id) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    requester TEXT NOT NULL REFERENCES devices(uuid) ON DELETE CASCADE,
    check_id TEXT NOT NULL,
    challenge TEXT NOT NULL,
    expires_at INTEGER NOT NULL,
    responded_at INTEGER NOT NULL DEFAULT 0
) WITHOUT ROWID;
CREATE INDEX windows_boot_expiry ON windows_boot_checks(expires_at);
CREATE TRIGGER windows_boot_machine_changed
AFTER UPDATE OF state, version, online_until, device_uuid, last_role ON managed_machines
WHEN NEW.state <> 'bound' OR NEW.version <> OLD.version OR NEW.online_until = 0 OR NEW.device_uuid IS NOT OLD.device_uuid OR NEW.last_role <> 'agent'
BEGIN
    DELETE FROM windows_boot_checks WHERE machine_id=OLD.id;
END;
CREATE TRIGGER windows_boot_requester_changed
AFTER UPDATE OF account_id, status ON devices
WHEN NEW.account_id <> OLD.account_id OR NEW.status <> 'active'
BEGIN
    DELETE FROM windows_boot_checks WHERE requester=OLD.uuid;
END;
