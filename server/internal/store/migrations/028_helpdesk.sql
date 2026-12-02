CREATE TABLE helpdesk_tickets (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    requester TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    technician TEXT NOT NULL DEFAULT '',
    subject TEXT NOT NULL,
    state TEXT NOT NULL DEFAULT 'open' CHECK (state IN ('open','closed','cancelled')),
    revision INTEGER NOT NULL DEFAULT 1,
    created_at INTEGER NOT NULL,
    sla_seconds INTEGER NOT NULL,
    due_at INTEGER NOT NULL,
    closed_at INTEGER,
    rating INTEGER CHECK (rating BETWEEN 1 AND 5),
    notice TEXT NOT NULL DEFAULT ''
);
CREATE INDEX helpdesk_queue ON helpdesk_tickets(organization_id,created_at DESC,id DESC);

-- Keep the marker even when the ticket is deleted so a linked code cannot fall back to public claim.
ALTER TABLE assist_invites ADD COLUMN helpdesk_ticket TEXT NOT NULL DEFAULT '';
CREATE TABLE helpdesk_attempts (
    invite TEXT PRIMARY KEY,
    ticket TEXT NOT NULL REFERENCES helpdesk_tickets(id) ON DELETE CASCADE,
    linked_at INTEGER NOT NULL,
    state TEXT NOT NULL,
    session_id TEXT NOT NULL DEFAULT '',
    active_at INTEGER,
    ended_at INTEGER
);
CREATE INDEX helpdesk_attempts_ticket ON helpdesk_attempts(ticket,linked_at DESC);
CREATE UNIQUE INDEX helpdesk_attempts_live ON helpdesk_attempts(ticket) WHERE ended_at IS NULL;
