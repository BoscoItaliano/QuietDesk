-- A signed agent heartbeat can announce one Windows listener, independently
-- of the user's desktop. Keep the address out of the general device directory.
ALTER TABLE managed_machines ADD COLUMN windows_sign_in TEXT NOT NULL DEFAULT '';

CREATE VIEW personal_windows_agents AS
SELECT m.id, m.windows_sign_in
FROM managed_machines m
JOIN devices d ON d.uuid=m.device_uuid AND d.account_id=m.account_id
WHERE m.state='bound' AND d.platform='windows' AND d.status='active'
  AND NOT EXISTS(SELECT 1 FROM organization_machines o WHERE o.machine_id=m.id)
  AND NOT EXISTS(SELECT 1 FROM settings s WHERE s.key='managed.host-access:'||d.uuid);

CREATE TRIGGER clear_windows_sign_in AFTER UPDATE OF state,online_until,version ON managed_machines
WHEN NEW.windows_sign_in<>'' AND (NEW.state<>'bound' OR NEW.online_until=0 OR NEW.version<>OLD.version)
BEGIN
    UPDATE managed_machines SET windows_sign_in='' WHERE id=NEW.id;
END;

CREATE TRIGGER withdraw_personal_windows_sign_in AFTER INSERT ON organization_machines
BEGIN
    UPDATE managed_machines SET windows_sign_in='' WHERE id=NEW.machine_id;
END;
