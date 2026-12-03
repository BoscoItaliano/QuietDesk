-- Preserve a scope marker even after an organization is deleted.
ALTER TABLE assist_invites ADD COLUMN organization_id TEXT NOT NULL DEFAULT '';
