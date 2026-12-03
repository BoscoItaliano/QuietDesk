CREATE TABLE support_shifts (
    id TEXT PRIMARY KEY,
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    machine TEXT NOT NULL,
    starts_at INTEGER NOT NULL,
    ends_at INTEGER NOT NULL CHECK (starts_at < ends_at),
    zone TEXT NOT NULL,
    capacity INTEGER NOT NULL CHECK (capacity BETWEEN 1 AND 100),
    revision INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX support_shifts_schedule ON support_shifts(organization_id,machine,ends_at,starts_at);

CREATE TABLE support_bookings (
    id TEXT PRIMARY KEY,
    shift TEXT NOT NULL REFERENCES support_shifts(id) ON DELETE CASCADE,
    ticket TEXT NOT NULL REFERENCES helpdesk_tickets(id) ON DELETE CASCADE,
    starts_at INTEGER NOT NULL,
    ends_at INTEGER NOT NULL CHECK (starts_at < ends_at),
    state TEXT NOT NULL DEFAULT 'waiting' CHECK (state IN ('waiting','claimed','released','cancelled','expired','rescheduled')),
    technician TEXT NOT NULL DEFAULT '',
    claimed_at INTEGER,
    ended_at INTEGER,
    revision INTEGER NOT NULL DEFAULT 1
);
CREATE INDEX support_bookings_window ON support_bookings(shift,ends_at,starts_at);
CREATE INDEX support_bookings_expiry ON support_bookings(ends_at) WHERE ended_at IS NULL;
CREATE UNIQUE INDEX support_bookings_live_ticket ON support_bookings(ticket) WHERE ended_at IS NULL;
CREATE INDEX support_bookings_technician ON support_bookings(technician,ends_at) WHERE state='claimed';

ALTER TABLE helpdesk_attempts ADD COLUMN booking TEXT NOT NULL DEFAULT '';
ALTER TABLE helpdesk_attempts ADD COLUMN technician_account TEXT NOT NULL DEFAULT '';
UPDATE helpdesk_attempts SET technician_account=COALESCE(
    (SELECT technician_account FROM assist_invites WHERE id=helpdesk_attempts.invite),'')
WHERE active_at IS NOT NULL;
