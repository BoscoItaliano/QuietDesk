package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/audit"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/organizations"
	"quietdesk/server/internal/store"
)

// This subprocess runs the production CLI with an explicit, isolated environment.
func TestRecoveryServerProcess(t *testing.T) {
	dir := os.Getenv("QD_RECOVERY_TEST_DIR")
	if dir == "" {
		return
	}
	args := []string{"serve", "--data-dir", dir, "--master-key-file", os.Getenv("QD_RECOVERY_TEST_KEY"),
		"--listen", "127.0.0.1:0", "--behind-proxy", "--public-url", "https://recovery.example.test"}
	if err := run(t.Context(), args, os.Stdin, os.Stdout, os.Stderr); err != nil {
		t.Fatal(err)
	}
}

func TestSingleWriterRecoveryDrill(t *testing.T) {
	ctx := t.Context()
	primary, key, _ := opsFiles(t)
	standby := t.TempDir()
	wrongKey := writeOpsKey(t, filepath.Join(standby, "wrong.key"))
	snapshot := filepath.Join(t.TempDir(), "backup.sqlite")
	failback := filepath.Join(t.TempDir(), "failback.sqlite")
	ops(t, ctx, primary, key, "init")

	edit := func(dir string, action func(*sql.DB)) {
		t.Helper()
		db, err := store.Open(ctx, dir, false)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		action(db)
	}
	write := func(db *sql.DB, query string) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query); err != nil {
			t.Fatal(err)
		}
	}
	issue := func(db *sql.DB, tenant string) (organizations.ManagementToken, error) {
		clk := clock.Func(time.Now)
		service := organizations.Service{DB: db, Clock: clk, Audit: audit.Log{Clock: clk}}
		return service.IssueManagementToken(ctx, auth.Actor{AccountID: tenant}, tenant, organizations.AuditRead, 1)
	}

	var old, fresh organizations.ManagementToken
	edit(primary, func(db *sql.DB) {
		write(db, `INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
			VALUES ('left','left','Left','fixture',1,1), ('right','right','Right','fixture',1,1);
			BEGIN; INSERT INTO organizations(id,name,owner_id) VALUES ('left','Left','left'), ('right','Right','right');
			INSERT INTO organization_members VALUES ('left','left','admin'), ('right','right','admin'); COMMIT;`)
		for i := range 10 {
			token, err := issue(db, "left")
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				old = token
			}
		}
		_, err := issue(db, "left")
		var failure auth.Failure
		if !errors.As(err, &failure) || failure.Response.Error.Code != wire.CodeOrganizationConflict {
			t.Fatalf("eleventh token should hit the tenant quota: %v", err)
		}
		if _, err := issue(db, "right"); err != nil {
			t.Fatal("quota leaked across tenants:", err)
		}
		write(db, `UPDATE accounts SET email='left@example.invalid',email_verified=1 WHERE id='left';
			INSERT INTO organization_notice_subscriptions VALUES ('left','left');
			INSERT INTO organization_webhooks(id,organization_id,account_id,scope,endpoint,key_id,signing_key)
			VALUES ('hook','left','left','audit:export','https://outbound.invalid','old-key',x'01');
			INSERT INTO audit(organization_id,actor_kind,actor_id,action,target,ip,detail_json,at,outcome)
			VALUES ('left','account','left','organization.device.offline','','','{}',unixepoch()+86400,'ok');
			UPDATE organization_webhook_deliveries SET lease='fixture',lease_until=unixepoch()+86400;`)
	})
	t.Log("tenant quota rejected the eleventh token and admitted a separate tenant")

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command := func(ctx context.Context, dir string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, executable, "-test.run=^TestRecoveryServerProcess$")
		cmd.Env = []string{"QD_RECOVERY_TEST_DIR=" + dir, "QD_RECOVERY_TEST_KEY=" + key}
		return cmd
	}
	var active *exec.Cmd
	stop := func() {
		t.Helper()
		cmd := active
		if err := cmd.Process.Kill(); err != nil {
			t.Fatal(err)
		}
		if err := cmd.Wait(); err == nil || cmd.ProcessState == nil || cmd.ProcessState.Success() {
			t.Fatalf("expected confirmed process failure: %v", err)
		}
		active = nil
	}
	t.Cleanup(func() {
		if active != nil {
			_ = active.Process.Kill()
			_ = active.Wait()
		}
	})

	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	t.Cleanup(client.CloseIdleConnections)
	request := func(origin, path, bearer string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+path, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("X-Forwarded-Proto", "https")
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		return client.Do(req)
	}
	ready := func(origin string) bool {
		resp, err := request(origin, "/healthz", "")
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		var health struct{ OK, Database, Keys bool }
		return resp.StatusCode == 200 && json.NewDecoder(resp.Body).Decode(&health) == nil &&
			health.OK && health.Database && health.Keys
	}
	start := func(dir string) string {
		t.Helper()
		if active != nil {
			return "" // The drill supervisor has not fenced the previous writer.
		}
		logPath := filepath.Join(t.TempDir(), "process.log")
		logFile, err := os.Create(logPath)
		if err != nil {
			t.Fatal(err)
		}
		cmd := command(ctx, dir)
		cmd.Stdout, cmd.Stderr = logFile, logFile
		err = cmd.Start()
		logFile.Close()
		if err != nil {
			t.Fatal(err)
		}
		active = cmd
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			data, _ := os.ReadFile(logPath)
			for _, line := range strings.Split(string(data), "\n") {
				var entry struct{ Msg, Address string }
				if json.Unmarshal([]byte(line), &entry) == nil && entry.Msg == "account server listening" {
					origin := "http://" + entry.Address
					if ready(origin) {
						return origin
					}
				}
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("isolated server did not reach database and signing readiness")
		return ""
	}
	info := func(origin string) wire.ServerInfo {
		t.Helper()
		resp, err := request(origin, wire.APIPrefix+"/server/info", "")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var info wire.ServerInfo
		if err := json.NewDecoder(resp.Body).Decode(&info); err != nil || resp.StatusCode != 200 ||
			info.ServerID == "" || len(info.CertKeys) == 0 || len(info.TicketKeys) == 0 {
			t.Fatalf("server identity unavailable: HTTP %d, %v", resp.StatusCode, err)
		}
		return info
	}
	auditStatus := func(origin, tenant, bearer string, want int) {
		t.Helper()
		resp, err := request(origin, wire.APIPrefix+"/organizations/"+tenant+"/audit", bearer)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		_, _ = io.Copy(io.Discard, resp.Body)
		if resp.StatusCode != want {
			t.Fatalf("audit returned %d, wanted %d", resp.StatusCode, want)
		}
	}

	origin := start(primary)
	before := info(origin)
	auditStatus(origin, "left", old.Secret, http.StatusOK)
	auditStatus(origin, "right", old.Secret, http.StatusForbidden)
	contenderCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	output, err := command(contenderCtx, primary).CombinedOutput()
	cancel()
	if err == nil || !strings.Contains(string(output), "already owns this data directory") {
		t.Fatal("second process did not hit the data-directory writer lock")
	}
	if start(standby) != "" {
		t.Fatal("supervisor started standby before fencing")
	}

	captureStarted := time.Now()
	ops(t, ctx, primary, key, "backup", "--out", snapshot)
	if err := runOps(ctx, primary, key, "restore", "--in", snapshot); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Fatalf("live restore did not hit the maintenance lock: %v", err)
	}
	edit(primary, func(db *sql.DB) {
		write(db, `UPDATE organizations SET name='Post-snapshot' WHERE id='left'`)
	})
	failure := time.Now()
	stop()
	if ready(origin) {
		t.Fatal("fenced writer still serves health")
	}
	if err := runOps(ctx, standby, wrongKey, "restore", "--in", snapshot); err == nil || !strings.Contains(err.Error(), "master key") {
		t.Fatalf("wrong master key was not rejected: %v", err)
	}
	ops(t, ctx, standby, key, "restore", "--in", snapshot)
	recovered := start(standby)
	t.Logf("failure to standby database/signing readiness=%s; snapshot start to failure (RPO bound)=%s",
		time.Since(failure).Round(time.Millisecond), failure.Sub(captureStarted).Round(time.Millisecond))
	after := info(recovered)
	if before.ServerID != after.ServerID || !reflect.DeepEqual(before.CertKeys, after.CertKeys) ||
		!reflect.DeepEqual(before.TicketKeys, after.TicketKeys) {
		t.Fatal("recovered server changed identity or signing keys")
	}
	auditStatus(recovered, "left", old.Secret, http.StatusForbidden)
	edit(standby, func(db *sql.DB) {
		var name, state string
		var revoked, cleared, unleased bool
		var emailNotices int
		err := db.QueryRow(`SELECT (SELECT name FROM organizations WHERE id='left'),
			(SELECT revoked_at IS NOT NULL FROM organization_webhooks WHERE id='hook'),
			(SELECT signing_key IS NULL FROM organization_webhooks WHERE id='hook'),
			state, lease IS NULL AND lease_until=0,
			(SELECT count(*) FROM organization_notice_delivery WHERE account_id='left')
			FROM organization_webhook_deliveries WHERE destination='hook'`).
			Scan(&name, &revoked, &cleared, &state, &unleased, &emailNotices)
		if err != nil || name != "Left" || !revoked || !cleared || state != "cancelled" || !unleased || emailNotices != 1 {
			t.Fatalf("recovery point or webhook state incorrect: %q %q %t %t %t, %d notices (%v)", name, state, revoked, cleared, unleased, emailNotices, err)
		}
		fresh, err = issue(db, "left")
		if err != nil {
			t.Fatal(err)
		}
		write(db, `UPDATE organizations SET name='Written on standby' WHERE id='left'`)
	})
	auditStatus(recovered, "left", fresh.Secret, http.StatusOK)
	auditStatus(recovered, "right", fresh.Secret, http.StatusForbidden)
	t.Logf("failure to identity, recovery point, queue and replacement-token verification=%s; one post-snapshot change lost",
		time.Since(failure).Round(time.Millisecond))

	failbackStarted := time.Now()
	stop()
	ops(t, ctx, standby, key, "backup", "--out", failback)
	ops(t, ctx, primary, key, "restore", "--in", failback)
	returned := start(primary)
	auditStatus(returned, "left", fresh.Secret, http.StatusForbidden)
	edit(primary, func(db *sql.DB) {
		var name string
		if err := db.QueryRow("SELECT name FROM organizations WHERE id='left'").Scan(&name); err != nil || name != "Written on standby" {
			t.Fatalf("failback lost the new writer's change: %q (%v)", name, err)
		}
	})
	t.Logf("fenced failback using new writer snapshot=%s", time.Since(failbackStarted).Round(time.Millisecond))
}
