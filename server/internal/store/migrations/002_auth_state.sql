ALTER TABLE accounts ADD COLUMN totp_last_step INTEGER;
ALTER TABLE accounts ADD COLUMN auth_generation INTEGER NOT NULL DEFAULT 0;
ALTER TABLE accounts ADD COLUMN email_required INTEGER NOT NULL DEFAULT 0;
UPDATE accounts SET email_required=1 WHERE status='pending';
