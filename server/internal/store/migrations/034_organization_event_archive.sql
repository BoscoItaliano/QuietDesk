CREATE TABLE organization_event_archive (
    organization_id TEXT NOT NULL REFERENCES organizations(id) ON DELETE CASCADE,
    source_id INTEGER NOT NULL REFERENCES audit(id) ON DELETE CASCADE,
    controller TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    host TEXT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    controller_approved INTEGER NOT NULL DEFAULT 0,
    host_approved INTEGER NOT NULL DEFAULT 0,
    state TEXT NOT NULL DEFAULT 'pending' CHECK(state IN ('pending','archived','closed')),
    expires_at INTEGER NOT NULL,
    sealed_key BLOB,
    payload BLOB,
    ticket TEXT REFERENCES helpdesk_tickets(id) ON DELETE SET NULL,
    PRIMARY KEY (organization_id, source_id),
    CHECK (controller<>host),
    CHECK ((state='archived')=(sealed_key IS NOT NULL) AND (state='archived')=(payload IS NOT NULL)),
    CHECK (state<>'archived' OR (controller_approved=1 AND host_approved=1)),
    CHECK (ticket IS NULL OR state='archived')
);
CREATE INDEX organization_event_archive_expiry ON organization_event_archive(expires_at);
CREATE INDEX organization_event_archive_source ON organization_event_archive(source_id);
CREATE INDEX organization_event_archive_ticket ON organization_event_archive(ticket);

CREATE TRIGGER organization_archive_member_removed AFTER DELETE ON organization_members
BEGIN
    DELETE FROM organization_event_archive WHERE organization_id=OLD.organization_id
        AND OLD.account_id IN (controller,host);
END;
CREATE TRIGGER organization_archive_participant_disabled AFTER UPDATE OF status ON accounts
WHEN NEW.status<>'active' AND OLD.status='active'
BEGIN
    UPDATE organization_event_archive SET state='closed',sealed_key=NULL,payload=NULL,ticket=NULL
    WHERE OLD.id IN (controller,host);
END;

CREATE TRIGGER organization_archive_ticket_reassigned AFTER UPDATE OF technician ON helpdesk_tickets
WHEN NEW.technician<>OLD.technician
BEGIN
    UPDATE organization_event_archive SET ticket=NULL WHERE ticket=NEW.id AND controller<>NEW.technician;
END;
