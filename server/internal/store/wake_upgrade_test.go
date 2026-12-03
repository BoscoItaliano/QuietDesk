package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
)

func TestWakeMigrationPreservesVersion17MachineBinding(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, DatabaseName)
	old, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files[:17] {
		ddl, err := migrations.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec(string(ddl)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if _, err := old.Exec(`
		INSERT INTO meta VALUES('schema_version','17');
		INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
			VALUES('owner','owner','Owner','synthetic',1,1);
		INSERT INTO devices(uuid,account_id,nid,name,platform,model,app_version,os_version,sign_pub,caps_json,created_at)
			VALUES('device','owner',123456789,'Target','macos','','','',X'01','[]',1);
		INSERT INTO managed_machines(id,account_id,sign_pub,state,device_uuid,version,last_seen_at)
			VALUES('machine','owner',X'02','bound','device',3,40);
	`); err != nil {
		t.Fatal(err)
	}
	if err := old.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := Open(t.Context(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var bound string
	var seen, members int
	if err := db.QueryRow(`SELECT device_uuid,last_seen_at,(SELECT count(*) FROM wake_members)
		FROM managed_machines WHERE id='machine' AND state='bound' AND version=3`).Scan(&bound, &seen, &members); err != nil ||
		bound != "device" || seen != 40 || members != 0 {
		t.Fatalf("upgrade lost binding or opted in a machine: %q %d %d %v", bound, seen, members, err)
	}
	backups, err := filepath.Glob(path + ".backup-*")
	if err != nil || len(backups) != 1 {
		t.Fatalf("expected one pre-upgrade backup, got %v, %v", backups, err)
	}
}

func TestWakeMigrationPreservesVersion35RegistrationAndReceipt(t *testing.T) {
	const previous = 35
	root := t.TempDir()
	old, err := sql.Open("sqlite", filepath.Join(root, DatabaseName))
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil || len(files) <= previous || files[previous] != "migrations/036_wake_test_receipts.sql" {
		t.Fatalf("migration ordering: %v, %v", files, err)
	}
	for _, file := range files[:previous] {
		ddl, err := migrations.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := old.Exec(string(ddl)); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	_, err = old.Exec(`
		INSERT INTO meta VALUES('schema_version',35);
		INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
			VALUES('owner','owner','Owner','synthetic',1,1);
		INSERT INTO managed_machines(id,account_id,sign_pub,state,version)
			VALUES('target','owner',X'01','pending',1),('proxy','owner',X'02','pending',1);
		INSERT INTO wake_members(machine,account,site) VALUES('target','owner','site'),('proxy','owner','site');
		INSERT INTO wake_targets(target,proxy,mac) VALUES('target','proxy','02:00:00:00:00:91');
		INSERT INTO wake_jobs(id,account,requested_by,target,target_version,proxy,proxy_version,site,created,expires,state,claimed,sent)
			VALUES('job','owner','requester','target',1,'proxy',1,'site',1,121,'sent',2,3);
		INSERT INTO wake_keys(account,key,job,created) VALUES('owner','key','job',1);
	`)
	if closeErr := old.Close(); err != nil || closeErr != nil {
		t.Fatalf("prepare schema 35: %v, %v", err, closeErr)
	}
	db, err := Open(t.Context(), root, false)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var state, mac, jobDevice, enrolledDevice, provider, power string
	var forwarded bool
	var sent int64
	err = db.QueryRow(`SELECT j.state,j.sent,t.mac,j.test_device,t.test_device,j.test_provider,j.test_forwarded,j.test_power
		FROM wake_keys k JOIN wake_jobs j ON j.id=k.job JOIN wake_targets t ON t.target=j.target WHERE k.key='key'`).
		Scan(&state, &sent, &mac, &jobDevice, &enrolledDevice, &provider, &forwarded, &power)
	if err != nil || state != "sent" || sent != 3 || mac != "02:00:00:00:00:91" ||
		jobDevice != "" || enrolledDevice != "" || provider != "" || forwarded || power != "" {
		t.Fatalf("upgrade changed legacy enrollment or receipt: %s %d %s %q %q %q %t %q, %v",
			state, sent, mac, jobDevice, enrolledDevice, provider, forwarded, power, err)
	}
}
