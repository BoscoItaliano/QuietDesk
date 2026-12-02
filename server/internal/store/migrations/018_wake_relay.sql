CREATE TABLE wake_members (
    machine TEXT PRIMARY KEY REFERENCES managed_machines(id) ON DELETE CASCADE,
    account TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    site TEXT NOT NULL
);
CREATE INDEX wake_members_account ON wake_members(account, machine);

CREATE TABLE wake_targets (
    target TEXT PRIMARY KEY REFERENCES wake_members(machine) ON DELETE CASCADE,
    proxy TEXT NOT NULL REFERENCES wake_members(machine) ON DELETE CASCADE,
    mac TEXT NOT NULL
);
CREATE INDEX wake_targets_proxy ON wake_targets(proxy);

CREATE TABLE wake_jobs (
    id TEXT PRIMARY KEY,
    account TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    requested_by TEXT NOT NULL,
    target TEXT NOT NULL,
    target_version INTEGER NOT NULL,
    proxy TEXT NOT NULL,
    proxy_version INTEGER NOT NULL,
    site TEXT NOT NULL,
    created INTEGER NOT NULL,
    expires INTEGER NOT NULL,
    state TEXT NOT NULL DEFAULT 'pending',
    reason TEXT NOT NULL DEFAULT '',
    claimed INTEGER NOT NULL DEFAULT 0,
    proof TEXT NOT NULL DEFAULT '',
    sent INTEGER NOT NULL DEFAULT 0,
    online INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX wake_jobs_active ON wake_jobs(target)
    WHERE state IN ('pending','claimed','sent');
CREATE INDEX wake_jobs_proxy ON wake_jobs(proxy, created, id) WHERE state='pending';
CREATE INDEX wake_jobs_target_time ON wake_jobs(target, created);
CREATE INDEX wake_jobs_expires ON wake_jobs(expires);
CREATE INDEX wake_jobs_active_expiry ON wake_jobs(expires) WHERE state IN ('pending','claimed','sent');
CREATE TABLE wake_keys (
    account TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    key TEXT NOT NULL,
    job TEXT NOT NULL REFERENCES wake_jobs(id) ON DELETE CASCADE,
    created INTEGER NOT NULL,
    PRIMARY KEY (account, key)
);
CREATE INDEX wake_keys_rate ON wake_keys(account, created);
CREATE INDEX wake_keys_job ON wake_keys(job);

CREATE TRIGGER wake_target_removed AFTER DELETE ON wake_targets
BEGIN
    UPDATE wake_jobs SET state='revoked',reason='authorization_revoked'
    WHERE target=OLD.target AND state IN ('pending','claimed','sent');
END;

CREATE TRIGGER wake_machine_changed AFTER UPDATE OF version ON managed_machines
WHEN OLD.version<>NEW.version
BEGIN
    DELETE FROM wake_members WHERE machine=OLD.id;
END;

CREATE TRIGGER wake_account_inactive AFTER UPDATE OF status ON accounts
WHEN OLD.status='active' AND NEW.status<>'active'
BEGIN
    DELETE FROM wake_members WHERE account=OLD.id;
END;
