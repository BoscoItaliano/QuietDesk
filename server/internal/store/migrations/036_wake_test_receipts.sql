ALTER TABLE wake_targets ADD COLUMN test_device TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX wake_test_device_binding ON wake_targets(proxy, test_device) WHERE test_device <> '';

ALTER TABLE wake_jobs ADD COLUMN test_device TEXT NOT NULL DEFAULT '';
ALTER TABLE wake_jobs ADD COLUMN test_provider TEXT NOT NULL DEFAULT '';
ALTER TABLE wake_jobs ADD COLUMN test_forwarded INTEGER NOT NULL DEFAULT 0;
ALTER TABLE wake_jobs ADD COLUMN test_power TEXT NOT NULL DEFAULT '';
