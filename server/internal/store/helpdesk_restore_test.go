package store

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
)

func TestHelpdeskRestoreDiscardsLiveAuthorization(t *testing.T) {
	source := t.TempDir()
	db, err := Open(t.Context(), source, true)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	err = Transaction(t.Context(), db, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
			VALUES('owner','owner','Owner','synthetic',1,1);
			INSERT INTO organizations(id,name,owner_id) VALUES('org','Organization','owner');
			INSERT INTO organization_members VALUES('org','owner','member');
			INSERT INTO helpdesk_tickets(id,organization_id,requester,subject,created_at,sla_seconds,due_at)
				VALUES('ticket','org','owner','Synthetic',1,60,61);
			INSERT INTO assist_invites(id,code_digest,issued_by_guest,state,expires_at,helpdesk_ticket)
				VALUES('desk',x'01',1,'approved',unixepoch()+90,'ticket'),('personal',x'02',1,'approved',unixepoch()+90,'');
			INSERT INTO helpdesk_attempts(invite,ticket,linked_at,state,session_id)
				VALUES('desk','ticket',1,'approved','room-desk');
			INSERT INTO assist_sessions(invite,id,permission,handoff)
				VALUES('desk','room-desk','view',x'01'),('personal','room-personal','view',x'02');`)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	verify := func(context.Context, *sql.DB) error { return nil }
	backup := filepath.Join(t.TempDir(), "backup.db")
	if err := Backup(t.Context(), source, backup, verify); err != nil {
		t.Fatal(err)
	}
	destination := t.TempDir()
	if err := Restore(t.Context(), destination, backup, verify); err != nil {
		t.Fatal(err)
	}
	restored, err := Open(t.Context(), destination, false)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var deskRevoked, personalPreserved bool
	err = restored.QueryRow(`SELECT
		EXISTS (SELECT 1 FROM assist_invites i JOIN assist_sessions s ON s.invite=i.id
			JOIN helpdesk_attempts a ON a.invite=i.id WHERE i.id='desk' AND i.state='revoked'
			AND i.closed_at IS NOT NULL AND s.handoff IS NULL AND a.state='revoked'
			AND a.ended_at IS NOT NULL AND a.session_id='room-desk'),
		EXISTS (SELECT 1 FROM assist_invites i JOIN assist_sessions s ON s.invite=i.id
			WHERE i.id='personal' AND i.closed_at IS NULL AND s.handoff IS NOT NULL)`).
		Scan(&deskRevoked, &personalPreserved)
	if err != nil || !deskRevoked || !personalPreserved {
		t.Fatalf("restore outcome: desk revoked=%t, personal preserved=%t, error=%v", deskRevoked, personalPreserved, err)
	}
}
