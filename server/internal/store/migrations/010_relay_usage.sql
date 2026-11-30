ALTER TABLE accounts ADD COLUMN relay_rate_kbps INTEGER CHECK (relay_rate_kbps >= 0);
ALTER TABLE accounts ADD COLUMN relay_daily_bytes INTEGER CHECK (relay_daily_bytes >= 0);
ALTER TABLE relay_nodes ADD COLUMN usage_key_ciphertext BLOB;

CREATE TABLE relay_usage_issues (
    uid TEXT PRIMARY KEY,
    node TEXT NOT NULL,
    account TEXT NOT NULL,
    device TEXT NOT NULL,
    target TEXT NOT NULL,
    target_account TEXT NOT NULL,
    issued_day INTEGER NOT NULL
);

CREATE INDEX relay_usage_issues_account ON relay_usage_issues(account);
CREATE INDEX relay_usage_issues_target_account ON relay_usage_issues(target_account);

CREATE TABLE relay_usage_nonces (
    node TEXT NOT NULL,
    nonce TEXT NOT NULL,
    valid_until INTEGER NOT NULL,
    PRIMARY KEY (node, nonce)
);
CREATE INDEX relay_usage_nonces_expiry ON relay_usage_nonces(valid_until);

CREATE TABLE relay_usage_series (
    node TEXT NOT NULL,
    boot TEXT NOT NULL,
    uid TEXT NOT NULL,
    day INTEGER NOT NULL,
    tcp INTEGER NOT NULL,
    udp INTEGER NOT NULL,
    seconds INTEGER NOT NULL,
    PRIMARY KEY (node, boot, uid, day)
);

CREATE INDEX relay_usage_series_uid ON relay_usage_series(uid);

CREATE TABLE relay_usage_daily (
    node TEXT NOT NULL,
    account TEXT NOT NULL,
    day INTEGER NOT NULL,
    tcp INTEGER NOT NULL,
    udp INTEGER NOT NULL,
    seconds INTEGER NOT NULL,
    PRIMARY KEY (node, account, day)
);
CREATE INDEX relay_usage_daily_account ON relay_usage_daily(account, day);
CREATE INDEX relay_usage_daily_node ON relay_usage_daily(node, day);
