CREATE TABLE meta (
    key TEXT PRIMARY KEY,
    value TEXT NOT NULL
);
CREATE TABLE settings (
    key TEXT PRIMARY KEY,
    value_json TEXT NOT NULL
);
CREATE TABLE signing_keys (
    kid TEXT PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('cert', 'ticket')),
    public BLOB NOT NULL,
    private BLOB NOT NULL,
    created_at INTEGER NOT NULL,
    retired_at INTEGER,
    valid_through INTEGER NOT NULL DEFAULT 0
);
CREATE UNIQUE INDEX signing_key_active ON signing_keys (kind) WHERE retired_at IS NULL;

CREATE TABLE accounts (
    id TEXT PRIMARY KEY,
    username TEXT NOT NULL UNIQUE,
    email TEXT UNIQUE,
    email_verified INTEGER NOT NULL DEFAULT 0,
    display_name TEXT NOT NULL,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL DEFAULT 'user',
    status TEXT NOT NULL DEFAULT 'active',
    totp_secret BLOB,
    totp_enabled INTEGER NOT NULL DEFAULT 0,
    recovery_codes TEXT NOT NULL DEFAULT '[]',
    max_devices INTEGER,
    perms_json TEXT NOT NULL DEFAULT '{}',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    last_login_at INTEGER
);
CREATE TABLE email_codes (
    id TEXT PRIMARY KEY,
    email TEXT NOT NULL,
    purpose TEXT NOT NULL,
    code_hash BLOB NOT NULL,
    attempts INTEGER NOT NULL DEFAULT 0,
    expires_at INTEGER NOT NULL
);
CREATE INDEX email_codes_lookup ON email_codes (email, purpose, expires_at);
CREATE TABLE invites (
    code TEXT PRIMARY KEY,
    created_by TEXT REFERENCES accounts(id) ON DELETE SET NULL,
    max_uses INTEGER NOT NULL,
    used INTEGER NOT NULL DEFAULT 0,
    expires_at INTEGER NOT NULL,
    note TEXT NOT NULL DEFAULT ''
);
CREATE TABLE devices (
    uuid TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    nid INTEGER NOT NULL UNIQUE CHECK (nid BETWEEN 100000000 AND 999999999),
    name TEXT NOT NULL,
    platform TEXT NOT NULL,
    model TEXT NOT NULL,
    app_version TEXT NOT NULL,
    os_version TEXT NOT NULL,
    sign_pub BLOB NOT NULL,
    caps_json TEXT NOT NULL,
    status TEXT NOT NULL DEFAULT 'active',
    created_at INTEGER NOT NULL,
    last_seen_at INTEGER,
    last_ip TEXT,
    revoked_at INTEGER
);
CREATE INDEX devices_account ON devices (account_id, status);
CREATE TABLE enroll_tokens (
    token_hash BLOB PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    created_by TEXT NOT NULL,
    expires_at INTEGER NOT NULL,
    used_at INTEGER
);
CREATE TABLE device_codes (
    user_code TEXT PRIMARY KEY,
    poll_token_hash BLOB NOT NULL UNIQUE,
    device_json TEXT NOT NULL,
    sign_pub BLOB NOT NULL,
    status TEXT NOT NULL DEFAULT 'pending',
    account_id TEXT REFERENCES accounts(id) ON DELETE CASCADE,
    ip TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE TABLE web_links (
    token_hash BLOB PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL,
    used_at INTEGER
);
CREATE TABLE web_sessions (
    id_hash BLOB PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    csrf TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    last_seen_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    ip TEXT NOT NULL,
    user_agent TEXT NOT NULL
);
CREATE INDEX web_sessions_account ON web_sessions (account_id);
CREATE TABLE events (
    seq INTEGER PRIMARY KEY AUTOINCREMENT,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    device_uuid TEXT,
    type TEXT NOT NULL,
    data_json TEXT NOT NULL,
    created_at INTEGER NOT NULL
);
CREATE INDEX events_account ON events (account_id, seq);
CREATE INDEX events_created ON events (created_at);

CREATE TABLE hs_instances (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    control_url TEXT NOT NULL UNIQUE,
    api_key BLOB NOT NULL,
    api_key_expires_at INTEGER,
    max_accounts INTEGER NOT NULL,
    max_nodes INTEGER NOT NULL,
    isolation TEXT NOT NULL DEFAULT 'explicit',
    grants_enabled INTEGER NOT NULL DEFAULT 0,
    max_active_grants INTEGER NOT NULL DEFAULT 0,
    enabled INTEGER NOT NULL DEFAULT 1,
    health_json TEXT NOT NULL DEFAULT '{}'
);
CREATE TABLE account_hs (
    account_id TEXT PRIMARY KEY REFERENCES accounts(id) ON DELETE CASCADE,
    instance_id TEXT NOT NULL REFERENCES hs_instances(id),
    hs_user_id TEXT NOT NULL,
    hs_user_name TEXT NOT NULL,
    UNIQUE (instance_id, hs_user_id),
    UNIQUE (instance_id, hs_user_name)
);
CREATE INDEX account_hs_instance ON account_hs (instance_id);
CREATE TABLE device_nodes (
    device_uuid TEXT NOT NULL REFERENCES devices(uuid) ON DELETE CASCADE,
    line_id TEXT NOT NULL,
    ip TEXT NOT NULL,
    hostname TEXT NOT NULL,
    hs_node_id TEXT,
    verified INTEGER NOT NULL DEFAULT 0,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (device_uuid, line_id)
);
CREATE TABLE audit (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    at INTEGER NOT NULL,
    actor_kind TEXT NOT NULL,
    actor_id TEXT NOT NULL,
    action TEXT NOT NULL,
    target TEXT NOT NULL,
    ip TEXT NOT NULL,
    detail_json TEXT NOT NULL
);
CREATE INDEX audit_timeline ON audit (at);
