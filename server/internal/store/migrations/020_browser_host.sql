CREATE TABLE browser_host_sessions (
    route TEXT PRIMARY KEY,
    device_uuid TEXT NOT NULL REFERENCES devices(uuid) ON DELETE CASCADE,
    origin TEXT NOT NULL,
    fingerprint TEXT NOT NULL,
    expires_at INTEGER NOT NULL,
    host_seen_at INTEGER NOT NULL,
    web_session BLOB REFERENCES web_sessions(id_hash) ON DELETE CASCADE,
    browser_device TEXT,
    ticket_hash BLOB UNIQUE,
    offer BLOB,
    offer_claimed INTEGER NOT NULL DEFAULT 0,
    answer BLOB,
    answer_claimed INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX browser_host_device ON browser_host_sessions(device_uuid);
CREATE INDEX browser_host_expiry ON browser_host_sessions(expires_at);
CREATE INDEX browser_host_web_session ON browser_host_sessions(web_session);
