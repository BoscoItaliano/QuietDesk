CREATE TABLE request_nonces (
    digest BLOB PRIMARY KEY,
    expires_ns INTEGER NOT NULL
) WITHOUT ROWID;

CREATE INDEX request_nonces_expiry ON request_nonces(expires_ns);
