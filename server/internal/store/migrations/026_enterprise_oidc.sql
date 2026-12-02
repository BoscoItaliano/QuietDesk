CREATE VIEW oidc_eligible_accounts AS
SELECT m.organization_id, m.account_id
FROM organization_members m JOIN accounts a ON a.id=m.account_id
WHERE a.status='active' AND a.role='user' AND NOT EXISTS (
    SELECT 1 FROM organization_members other
    WHERE other.account_id=m.account_id AND other.organization_id<>m.organization_id
);

CREATE TABLE oidc_links (
    id INTEGER PRIMARY KEY,
    organization_id TEXT NOT NULL,
    account_id TEXT NOT NULL,
    issuer TEXT NOT NULL,
    client_id TEXT NOT NULL,
    subject TEXT NOT NULL COLLATE BINARY,
    UNIQUE(organization_id, issuer, subject),
    UNIQUE(organization_id, issuer, account_id),
    FOREIGN KEY(organization_id, account_id)
        REFERENCES organization_members(organization_id, account_id) ON DELETE CASCADE
);

ALTER TABLE web_sessions ADD COLUMN oidc_link_id INTEGER REFERENCES oidc_links(id) ON DELETE CASCADE;
CREATE INDEX web_sessions_oidc_link ON web_sessions(oidc_link_id) WHERE oidc_link_id IS NOT NULL;

CREATE TRIGGER oidc_revoke_on_org_join AFTER INSERT ON organization_members
BEGIN
    DELETE FROM web_sessions WHERE account_id=NEW.account_id AND oidc_link_id IS NOT NULL;
END;

CREATE TRIGGER oidc_revoke_on_role_change AFTER UPDATE OF role ON accounts
WHEN NEW.role<>OLD.role
BEGIN
    DELETE FROM web_sessions WHERE account_id=NEW.id AND oidc_link_id IS NOT NULL;
END;

CREATE TABLE oidc_flows (
    browser_hash BLOB PRIMARY KEY,
    state_hash BLOB NOT NULL,
    nonce TEXT NOT NULL,
    provider_id TEXT NOT NULL,
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    issuer TEXT NOT NULL,
    client_id TEXT NOT NULL,
    session_hash BLOB REFERENCES web_sessions(id_hash) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL
);
CREATE INDEX oidc_flows_expiry ON oidc_flows(expires_at);

CREATE TABLE oidc_pending (
    browser_hash BLOB PRIMARY KEY,
    provider_id TEXT NOT NULL,
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    issuer TEXT NOT NULL,
    client_id TEXT NOT NULL,
    subject TEXT NOT NULL,
    acr TEXT NOT NULL,
    link_id INTEGER REFERENCES oidc_links(id) ON DELETE CASCADE,
    session_hash BLOB REFERENCES web_sessions(id_hash) ON DELETE CASCADE,
    expires_at INTEGER NOT NULL,
    CHECK ((link_id IS NULL) <> (session_hash IS NULL))
);
CREATE INDEX oidc_pending_expiry ON oidc_pending(expires_at);
