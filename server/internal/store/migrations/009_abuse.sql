CREATE TABLE device_bans (
    device_uuid TEXT PRIMARY KEY,
    account_id TEXT NOT NULL,
    sign_pub BLOB NOT NULL CHECK (length(sign_pub)=32),
    created_at INTEGER NOT NULL
);
CREATE INDEX device_bans_key ON device_bans(sign_pub);

CREATE TABLE account_bans (
    account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    reason TEXT NOT NULL,
    expires_at INTEGER,
    was_disabled INTEGER NOT NULL CHECK (was_disabled IN (0,1)),
    created_at INTEGER NOT NULL
);
CREATE INDEX account_bans_expiry ON account_bans(expires_at) WHERE expires_at IS NOT NULL;

CREATE TABLE ip_blocks (
    prefix TEXT PRIMARY KEY,
    family INTEGER NOT NULL CHECK (family IN (4,6)),
    first BLOB NOT NULL,
    last BLOB NOT NULL,
    expires_at INTEGER,
    created_at INTEGER NOT NULL
);
CREATE INDEX ip_blocks_range ON ip_blocks(family,first,last);

CREATE TABLE email_domain_blocks (
    domain TEXT PRIMARY KEY,
    created_at INTEGER NOT NULL
);

CREATE TABLE reports (
    id TEXT PRIMARY KEY,
    reporter_account TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    reporter_device TEXT NOT NULL,
    target_account TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    target_device TEXT NOT NULL,
    target_nid INTEGER NOT NULL,
    session_id TEXT NOT NULL,
    reason TEXT NOT NULL,
    note BLOB,
    status TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','handled','ignored')),
    created_at INTEGER NOT NULL
);
CREATE INDEX reports_queue ON reports(status,created_at);
CREATE INDEX reports_reporter_account ON reports(reporter_account);
CREATE INDEX reports_target_account ON reports(target_account);
CREATE INDEX reports_retention ON reports(created_at);
CREATE INDEX report_viewer_evidence ON sessions(viewer_account,viewer_device,created_at);
CREATE INDEX report_host_evidence ON sessions(host_account,host_device,created_at);
CREATE INDEX report_incoming_evidence ON events(account_id,device_uuid,json_extract(data_json,'$.session'))
    WHERE type='session.incoming';
CREATE TABLE report_usage (
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    at INTEGER NOT NULL
);
CREATE INDEX report_usage_by_account ON report_usage(account_id,at);
CREATE INDEX report_usage_retention ON report_usage(at);

ALTER TABLE audit ADD COLUMN account_id TEXT NOT NULL DEFAULT '';
CREATE INDEX audit_account_lookup ON audit(account_id,at) WHERE account_id <> '';
