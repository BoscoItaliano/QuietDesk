package store

import (
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestPhaseFourOperationsUpgradePreservesExistingState(t *testing.T) {
	const phaseThreeVersion = 8
	ctx := t.Context()
	directory := t.TempDir()
	filename := filepath.Join(directory, DatabaseName)
	if err := os.WriteFile(filename, nil, 0600); err != nil {
		t.Fatal(err)
	}
	legacy, err := openDatabase(filename, "rw", "journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	files, err := fs.Glob(migrations, "migrations/*.sql")
	if err != nil || len(files) < 12 {
		legacy.Close()
		t.Fatalf("all Phase Four migrations must be available: %v", err)
	}
	err = Transaction(ctx, legacy, func(tx *sql.Tx) error {
		for _, migration := range files[:phaseThreeVersion] {
			data, err := migrations.ReadFile(migration)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, string(data)); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO meta VALUES('schema_version',?)`, phaseThreeVersion); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
				VALUES('a','existing','Existing','fixture',1,1);
			INSERT INTO devices(uuid,account_id,nid,name,platform,model,app_version,os_version,sign_pub,caps_json,created_at)
				VALUES('d','a',100000001,'Existing device','macos','','0.8.0','14',X'42','[]',1);
			INSERT INTO hs_instances(id,name,control_url,api_key,max_accounts,max_nodes)
				VALUES('hs','Existing service','https://headscale.example.test',X'CAFE',8,16);
			INSERT INTO account_hs(account_id,instance_id,hs_user_id,hs_user_name) VALUES('a','hs','37','qd-existing');
			INSERT INTO device_nodes(device_uuid,line_id,ip,hostname,hs_node_id,verified,updated_at,account_id,hs_instance_id)
				VALUES('d','platform','100.64.0.17','qd-100000001','78',1,29,'a','hs')`)
		return err
	})
	legacy.Close()
	if err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(ctx, directory, false)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	var version, newTables, nid int
	var address, ciphertext string
	var drain, verified, managed bool
	if err := upgraded.QueryRow(`SELECT
		(SELECT value FROM meta WHERE key='schema_version'),
		(SELECT count(*) FROM sqlite_schema WHERE type='table' AND name IN ('reports','relay_usage_issues','device_approvals','hs_migrations','assist_invites','assist_sessions','managed_machines')),
		d.nid,n.ip,hex(h.api_key),h.drain,n.verified, m.id IS NOT NULL
		FROM devices d JOIN device_nodes n ON n.device_uuid=d.uuid
		JOIN account_hs a ON a.account_id=d.account_id AND a.instance_id=n.hs_instance_id
		JOIN hs_instances h ON h.id=a.instance_id
		LEFT JOIN managed_machines m ON m.device_uuid=d.uuid WHERE d.uuid='d'`).
		Scan(&version, &newTables, &nid, &address, &ciphertext, &drain, &verified, &managed); err != nil {
		t.Fatal(err)
	}
	if version != len(files) || newTables != 7 || nid != 100000001 || address != "100.64.0.17" || ciphertext != "CAFE" || drain || !verified || managed {
		t.Fatal("upgrade did not preserve the original assigned device and credential")
	}
	matches, err := filepath.Glob(filename + ".backup-*")
	if err != nil || len(matches) != 1 {
		t.Fatalf("expected a pre-upgrade snapshot, found %d: %v", len(matches), err)
	}
	backup, err := openDatabase(matches[0], "ro")
	if err != nil {
		t.Fatal(err)
	}
	defer backup.Close()
	original, err := currentVersion(ctx, backup, len(files))
	if err != nil || original != phaseThreeVersion {
		t.Fatalf("snapshot schema version %d, error %v", original, err)
	}
}
