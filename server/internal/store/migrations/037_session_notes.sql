CREATE TABLE session_notes (
    session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    sender_device TEXT NOT NULL REFERENCES devices(uuid) ON DELETE CASCADE,
    recipient_device TEXT NOT NULL REFERENCES devices(uuid) ON DELETE CASCADE,
    state TEXT NOT NULL CHECK (state IN ('allowed','pending','delivered','closed')),
    body TEXT,
    expires_at INTEGER NOT NULL
);
CREATE INDEX session_notes_sender ON session_notes(sender_device, expires_at);
CREATE INDEX session_notes_recipient ON session_notes(recipient_device, expires_at);
