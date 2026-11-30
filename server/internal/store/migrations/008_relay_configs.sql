CREATE TABLE account_relay_configs (
    id TEXT PRIMARY KEY,
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    name TEXT NOT NULL,
    address TEXT NOT NULL,
    access_key BLOB NOT NULL,
    cert_sha256 TEXT,
    UNIQUE (account_id, address)
);
