ALTER TABLE account_sessions ADD COLUMN viewer_sent INTEGER;
ALTER TABLE account_sessions ADD COLUMN viewer_received INTEGER;
ALTER TABLE account_sessions ADD COLUMN viewer_direct_sent INTEGER;
ALTER TABLE account_sessions ADD COLUMN viewer_direct_received INTEGER;
ALTER TABLE account_sessions ADD COLUMN host_sent INTEGER;
ALTER TABLE account_sessions ADD COLUMN host_received INTEGER;
ALTER TABLE account_sessions ADD COLUMN host_direct_sent INTEGER;
ALTER TABLE account_sessions ADD COLUMN host_direct_received INTEGER;
ALTER TABLE account_sessions ADD COLUMN bytes INTEGER;
ALTER TABLE account_sessions ADD COLUMN direct_bytes INTEGER;

CREATE INDEX account_sessions_traffic ON account_sessions(ended_at, account_id) WHERE direct_bytes IS NOT NULL;
CREATE INDEX account_sessions_account_traffic ON account_sessions(account_id, ended_at) WHERE direct_bytes IS NOT NULL;
