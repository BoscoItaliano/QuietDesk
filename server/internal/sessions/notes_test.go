package sessions

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/store"
)

func TestSessionNoteOfflineDeliveryAndIsolation(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	db, err := store.Open(ctx, root, true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if err := config.Update(ctx, db, func(c *config.Settings) error { c.IDConnect = true; return nil }); err != nil {
		t.Fatal(err)
	}
	const id = "s_AAAAAAAAAAAAAAAAAAAAAA"
	const second = "s_AAAAAAAAAAAAAAAAAAAAAQ"
	const third = "s_AAAAAAAAAAAAAAAAAAAAAg"
	const fourth = "s_AAAAAAAAAAAAAAAAAAAAAw"
	_, err = db.Exec(`
		INSERT INTO accounts(id,username,display_name,password_hash,status,created_at,updated_at)
			VALUES('viewer','viewer','Viewer','synthetic','active',1,1),('host','host','Host','synthetic','active',1,1);
		INSERT INTO devices(uuid,account_id,nid,name,platform,model,app_version,os_version,sign_pub,caps_json,created_at)
			VALUES('sender','viewer',123456780,'Sender','macos','','','',X'01','[]',1),
			('recipient','host',123456781,'Recipient','macos','','','',X'02','["host"]',1),
			('other','host',123456782,'Other','macos','','','',X'03','[]',1);
	`)
	if err != nil {
		t.Fatal(err)
	}
	for _, session := range []string{id, second, third, fourth} {
		if _, err := db.Exec(`INSERT INTO sessions(id,viewer_device,viewer_account,viewer_nid,viewer_epoch,
			host_device,host_account,host_nid,host_epoch,state,created_at,started_at,expires_at)
			SELECT ?,'sender','viewer',123456780,(SELECT presence_epoch FROM devices WHERE uuid='sender'),
			'recipient','host',123456781,(SELECT presence_epoch FROM devices WHERE uuid='recipient'),
			'active',1,2,1000`, session); err != nil {
			t.Fatal(err)
		}
	}
	service := Service{DB: db, Clock: clock.Func(func() time.Time { return time.Unix(100, 0) })}
	viewer := auth.Actor{DeviceUUID: "sender", AccountID: "viewer"}
	host := auth.Actor{DeviceUUID: "recipient", AccountID: "host"}
	other := auth.Actor{DeviceUUID: "other", AccountID: "host"}
	call := func(actor auth.Actor, action, session, body string) (wire.SessionNotesResponse, error) {
		t.Helper()
		return service.SessionNotes(ctx, actor, wire.SessionNotesRequest{Action: action, Session: session, Body: body})
	}
	require := func(actor auth.Actor, action, session, body string, want error) wire.SessionNotesResponse {
		t.Helper()
		got, err := call(actor, action, session, body)
		if !errors.Is(err, want) {
			t.Fatalf("%s %s: %v, want %v", action, session, err, want)
		}
		return got
	}
	require(viewer, "send", id, "premature", notAllowed)
	require(other, "allow", id, "", notFound)
	for _, session := range []string{id, second, third, fourth} {
		require(host, "allow", session, "", nil)
	}
	if _, err := db.Exec(`UPDATE sessions SET state='ended',result='ok',ended_at=20`); err != nil {
		t.Fatal(err)
	}
	require(viewer, "send", id, "synthetic hello", nil)
	require(viewer, "send", id, "synthetic hello", nil)
	require(viewer, "send", id, "different message", notAllowed)
	if got := require(other, "list", "", "", nil); len(got.Notes) != 0 {
		t.Fatalf("other device saw inbox: %+v", got)
	}
	before := require(host, "list", "", "", nil)
	for _, note := range before.Notes {
		if note.Body != "" {
			t.Fatalf("list disclosed unread content: %+v", note)
		}
	}
	require(viewer, "send", second, "cancel me", nil)
	require(viewer, "cancel", second, "", nil)
	require(host, "open", second, "", notFound)
	require(other, "open", id, "", notFound)
	for i := 0; i < 2; i++ {
		got := require(host, "open", id, "", nil)
		if len(got.Notes) != 1 || got.Notes[0].Session != id || got.Notes[0].Body != "synthetic hello" {
			t.Fatalf("claim %d: %+v", i, got)
		}
	}
	require(viewer, "cancel", id, "", notFound)
	require(host, "delete", id, "", nil)
	require(viewer, "send", id, "replay after deletion", notAllowed)
	require(viewer, "send", third, "restore must remove this", nil)
	require(viewer, "send", fourth, "delete account must remove this", nil)
	snapshot := filepath.Join(t.TempDir(), "snapshot.db")
	verify := func(context.Context, *sql.DB) error { return nil }
	if err := store.Backup(ctx, root, snapshot, verify); err != nil {
		t.Fatal(err)
	}
	recovery := t.TempDir()
	if err := store.Restore(ctx, recovery, snapshot, verify); err != nil {
		t.Fatal(err)
	}
	restored, err := store.Open(ctx, recovery, false)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	service.DB = restored
	require(host, "open", third, "", notFound)
	require(viewer, "send", third, "cannot replay", notAllowed)
	if notes := require(host, "list", "", "", nil).Notes; len(notes) != 0 {
		t.Fatalf("restored inbox: %+v", notes)
	}
	service.DB = db
	if _, err := db.Exec(`DELETE FROM accounts WHERE id='viewer'`); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow(`SELECT count(*) FROM session_notes`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("deleted account left %d message rows: %v", count, err)
	}
}
