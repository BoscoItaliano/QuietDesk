CREATE TABLE address_book_entries (
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    ref_kind TEXT NOT NULL,
    ref_id TEXT NOT NULL,
    version INTEGER NOT NULL,
    deleted INTEGER NOT NULL,
    value_json TEXT NOT NULL,
    PRIMARY KEY (account_id, ref_kind, ref_id)
);
CREATE UNIQUE INDEX address_book_cursor ON address_book_entries(account_id, version);

CREATE TABLE address_book_receipts (
    account_id TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    mutation_id TEXT NOT NULL,
    request_hash BLOB NOT NULL,
    entry_json TEXT NOT NULL,
    PRIMARY KEY (account_id, mutation_id)
);
