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
				VALUES('ticket','org','owner','Synthetic',1,60,61),('upcoming','org','owner','Upcoming',1,60,61);
			INSERT INTO support_shifts(id,organization_id,machine,starts_at,ends_at,zone,capacity)
				VALUES('shift','org','machine',1,unixepoch()+3600,'UTC',2);
			INSERT INTO support_bookings(id,shift,ticket,starts_at,ends_at,state,technician,claimed_at)
				VALUES('seat','shift','ticket',1,unixepoch()+3600,'claimed','owner',2),
				      ('next','shift','upcoming',unixepoch()+50,unixepoch()+3600,'waiting','',NULL);
			INSERT INTO assist_invites(id,code_digest,issued_by_guest,state,expires_at,helpdesk_ticket)
				VALUES('desk',x'01',1,'active',unixepoch()+90,'ticket'),('personal',x'02',1,'approved',unixepoch()+90,'');
			INSERT INTO helpdesk_attempts(invite,ticket,linked_at,state,session_id,active_at,booking,technician_account)
				VALUES('desk','ticket',1,'active','room-desk',3,'seat','owner');
			INSERT INTO assist_sessions(invite,id,permission,handoff)
				VALUES('desk','room-desk','view',x'01'),('personal','room-personal','view',x'02');
            INSERT INTO organization_management_tokens(id,organization_id,account_id,token_hash,scope,expires_at)
                VALUES('management','org','owner',x'1234','audit:export',unixepoch()+600);
            INSERT INTO organization_webhooks(id,organization_id,account_id,scope,endpoint,key_id,signing_key)
                VALUES('webhook','org','owner','helpdesk:signal','https://example.test/fixture','kid',x'01');
            INSERT INTO audit(at,actor_kind,actor_id,action,target,ip,detail_json,organization_id,outcome)
                VALUES(1,'account','owner','helpdesk.create','ticket','','{}','org','ok');`)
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
	var released, waiting bool
	err = restored.QueryRow(`SELECT EXISTS(SELECT 1 FROM support_bookings b JOIN helpdesk_attempts a ON a.booking=b.id
		WHERE b.id='seat' AND b.state='released' AND b.ended_at=a.ended_at AND b.revision=2),
		EXISTS(SELECT 1 FROM support_bookings WHERE id='next' AND state='waiting' AND ended_at IS NULL AND revision=1)`).
		Scan(&released, &waiting)
	if err != nil || !released || !waiting {
		t.Fatalf("restored booking released=%t upcoming=%t: %v", released, waiting, err)
	}
	var deskRevoked, personalPreserved, managementRevoked, webhookRevoked bool
	err = restored.QueryRow(`SELECT
		EXISTS (SELECT 1 FROM assist_invites i JOIN assist_sessions s ON s.invite=i.id
			JOIN helpdesk_attempts a ON a.invite=i.id WHERE i.id='desk' AND i.state='revoked'
			AND i.closed_at IS NOT NULL AND s.handoff IS NULL AND a.state='revoked'
			AND a.ended_at IS NOT NULL AND a.session_id='room-desk'),
		EXISTS (SELECT 1 FROM assist_invites i JOIN assist_sessions s ON s.invite=i.id
			WHERE i.id='personal' AND i.closed_at IS NULL AND s.handoff IS NOT NULL),
        EXISTS (SELECT 1 FROM organization_management_tokens WHERE id='management' AND revoked_at IS NOT NULL),
        EXISTS (SELECT 1 FROM organization_webhooks w JOIN organization_webhook_deliveries d ON d.destination=w.id
            WHERE w.id='webhook' AND w.revoked_at IS NOT NULL AND w.signing_key IS NULL AND d.state='cancelled')`).
		Scan(&deskRevoked, &personalPreserved, &managementRevoked, &webhookRevoked)
	if err != nil || !deskRevoked || !personalPreserved || !managementRevoked || !webhookRevoked {
		t.Fatalf("restore outcome: desk revoked=%t, personal preserved=%t, management revoked=%t, webhook revoked=%t, error=%v", deskRevoked, personalPreserved, managementRevoked, webhookRevoked, err)
	}
}
