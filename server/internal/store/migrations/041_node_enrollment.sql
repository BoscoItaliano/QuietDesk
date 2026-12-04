CREATE TABLE docker_node_enrollments (
    digest BLOB PRIMARY KEY,
    kind TEXT NOT NULL CHECK (kind IN ('headscale', 'relay')),
    issuer TEXT NOT NULL,
    node_id TEXT NOT NULL,
    name TEXT NOT NULL,
    address TEXT NOT NULL,
    expires_at INTEGER NOT NULL
);
CREATE INDEX docker_node_enrollments_expiry ON docker_node_enrollments(expires_at);
