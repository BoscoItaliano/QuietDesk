ALTER TABLE hs_instances ADD COLUMN policy_pending_hash TEXT;

CREATE TABLE relay_nodes (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    address TEXT NOT NULL,
    cert_sha256 TEXT,
    region TEXT NOT NULL DEFAULT '',
    enabled INTEGER NOT NULL DEFAULT 1,
    health_json TEXT NOT NULL DEFAULT '{}'
);

CREATE TABLE sessions (
    id TEXT PRIMARY KEY,
    viewer_device TEXT NOT NULL,
    viewer_account TEXT NOT NULL,
    viewer_nid INTEGER NOT NULL,
    viewer_epoch INTEGER NOT NULL,
    host_device TEXT NOT NULL,
    host_account TEXT NOT NULL,
    host_nid INTEGER NOT NULL,
    host_epoch INTEGER NOT NULL,
    line INTEGER NOT NULL DEFAULT 0,
    relay_node TEXT,
    route TEXT NOT NULL DEFAULT '',
    state TEXT NOT NULL CHECK (state IN ('preparing','offered','active','ended')),
    result TEXT,
    ended_by TEXT,
    bad_secret_at INTEGER,
    created_at INTEGER NOT NULL,
    started_at INTEGER,
    ended_at INTEGER,
    last_heartbeat_at INTEGER,
    expires_at INTEGER NOT NULL
);
CREATE INDEX sessions_live_account ON sessions(viewer_account, expires_at) WHERE state <> 'ended';
CREATE INDEX sessions_live_expiry ON sessions(expires_at) WHERE state <> 'ended';
CREATE INDEX sessions_abuse_account ON sessions(viewer_account, bad_secret_at) WHERE bad_secret_at IS NOT NULL;
CREATE INDEX sessions_abuse_target ON sessions(host_device, bad_secret_at) WHERE bad_secret_at IS NOT NULL;
CREATE INDEX sessions_ended_retention ON sessions(ended_at) WHERE state='ended';

CREATE TABLE hs_grants (
    id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    instance_id TEXT NOT NULL REFERENCES hs_instances(id),
    src_ip TEXT NOT NULL,
    dst_ip TEXT NOT NULL,
    dst_port INTEGER NOT NULL CHECK (dst_port BETWEEN 1 AND 65535),
    expires_at INTEGER NOT NULL
);
CREATE INDEX hs_grants_instance ON hs_grants(instance_id, expires_at);

CREATE TABLE session_attempts (
    viewer_account TEXT NOT NULL,
    viewer_device TEXT NOT NULL,
    source_ip TEXT NOT NULL,
    target_nid INTEGER NOT NULL,
    at INTEGER NOT NULL
);
CREATE INDEX session_attempts_account ON session_attempts(viewer_account, at, target_nid);
CREATE INDEX session_attempts_target ON session_attempts(viewer_account, target_nid, at);
CREATE INDEX session_attempts_device ON session_attempts(viewer_device, at);
CREATE INDEX session_attempts_ip ON session_attempts(source_ip, at);
CREATE INDEX session_attempts_retention ON session_attempts(at);

CREATE TABLE session_blocks (
    account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    until INTEGER NOT NULL
);
