package server

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
	"quietdesk/server/internal/retention"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
)

func TestOrganizationArchiveConsentReviewAndRecovery(t *testing.T) {
	f := newFixture(t, false)
	ctx := t.Context()
	hostAccount, hostDevice := organizationFixtureAccount(t, f, "archive-host", "user")
	controllerAccount, controllerDevice := organizationFixtureAccount(t, f, "archive-controller", "user")
	reviewerAccount, reviewerDevice := organizationFixtureAccount(t, f, "archive-reviewer", "user")
	_, otherDevice := organizationFixtureAccount(t, f, "archive-other", "user")
	org := organizationCreate(t, hostDevice, "Archive fixture")
	other := organizationCreate(t, otherDevice, "Foreign archive fixture")
	machine := organizationBind(t, f, hostDevice)
	organizationWrite(t, hostDevice, organizationCommand(t, "assign-machine", org, machine))
	for _, participant := range []struct {
		account wire.AccountSummary
		accept  func(string)
	}{
		{controllerAccount, func(code string) { organizationWrite(t, controllerDevice, organizationAccept(t, code)) }},
		{reviewerAccount, func(code string) { organizationWrite(t, reviewerDevice, organizationAccept(t, code)) }},
	} {
		code, _ := organizationInvite(t, hostDevice, org)
		participant.accept(code)
		role := organizationCommand(t, "set-role", org, participant.account.ID)
		role.Role = wire.OrganizationAdmin
		organizationWrite(t, hostDevice, role)
	}
	claim := func() (wire.OrganizationGrant, int64) {
		t.Helper()
		g := signed[wire.OrganizationGrant](t, controllerDevice, http.MethodPost, wire.OrganizationGrantIssuePath,
			wire.OrganizationGrantIssue{OrganizationID: org, MachineID: machine, Action: wire.OrganizationDesktopAction}, http.StatusOK)
		signed[wire.OrganizationGrantLease](t, hostDevice, http.MethodPost, wire.OrganizationGrantCheckPath,
			wire.OrganizationGrantCheck{Token: g.Token, SubjectAccount: controllerAccount.ID, SubjectDevice: controllerDevice.Device.UUID, Action: wire.OrganizationDesktopAction}, http.StatusOK)
		var source int64
		if err := f.db.QueryRow(`SELECT id FROM audit WHERE organization_id=? AND correlation_id=?
			AND action='organization.grant.claimed'`, org, g.ID).Scan(&source); err != nil {
			t.Fatal(err)
		}
		return g, source
	}
	host, controller, reviewer, foreign := newBrowser(f), newBrowser(f), newBrowser(f), newBrowser(f)
	host.login("archive-host", syntheticPass, "")
	controller.login("archive-controller", syntheticPass, "")
	reviewer.login("archive-reviewer", syntheticPass, "")
	foreign.login("archive-other", syntheticPass, "")
	base := "/me/organizations/" + org
	path := base + "/archive"
	foreignPath := "/me/organizations/" + other + "/archive"
	formFor := func(browser *browserFixture, action string, source int64) url.Values {
		t.Helper()
		body := browser.get(path, http.StatusOK).body
		return url.Values{"csrf": {hidden(t, body, "csrf")}, "action": {action}, "source": {strconv.FormatInt(source, 10)}}
	}
	var grant wire.OrganizationGrant
	var source int64
	detail := func() string { return path + "/" + strconv.FormatInt(source, 10) }
	assertData := func(state string, payload bool) {
		t.Helper()
		var actual string
		var hasData bool
		err := f.db.QueryRow(`SELECT state,sealed_key IS NOT NULL OR payload IS NOT NULL
			FROM organization_event_archive WHERE organization_id=? AND source_id=?`, org, source).Scan(&actual, &hasData)
		if state == "" && errors.Is(err, sql.ErrNoRows) {
			return
		}
		if err != nil || actual != state || hasData != payload {
			t.Fatalf("archive state=%q has bytes=%t err=%v, expected %q bytes=%t", actual, hasData, err, state, payload)
		}
	}
	grant, source = claim()
	if page := controller.get(path, http.StatusOK).body; !strings.Contains(page, "被控端均同意") || !strings.Contains(page, grant.ID) {
		t.Fatal("controller did not see the notice and selected source before consenting")
	}
	if page := host.get(path, http.StatusOK).body; !strings.Contains(page, grant.ID) {
		t.Fatal("host did not see the selected source")
	}
	reviewer.post(path, formFor(reviewer, "approve", source), http.StatusNotFound)
	reviewer.get(detail(), http.StatusNotFound)
	foreign.get(detail(), http.StatusNotFound)
	foreign.get(foreignPath+"/"+strconv.FormatInt(source, 10), http.StatusNotFound)
	assertData("", false)

	const syntheticClip = "synthetic-video-clip-sentinel-00011122"
	raw, err := http.NewRequestWithContext(ctx, http.MethodPost, f.test.URL+path, strings.NewReader(syntheticClip))
	if err != nil {
		t.Fatal(err)
	}
	raw.Header.Set("Content-Type", "video/mp4")
	for _, cookie := range controller.cookies {
		raw.AddCookie(cookie)
	}
	resp, err := f.test.Client().Do(raw)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("media body was accepted: %d", resp.StatusCode)
	}
	assertData("", false)
	controllerApproval := formFor(controller, "approve", source)
	controller.post(path, controllerApproval, http.StatusSeeOther)
	controller.post(path, controllerApproval, http.StatusSeeOther)
	assertData("pending", false)
	host.post(path, formFor(host, "revoke", source), http.StatusSeeOther)
	controller.post(path, controllerApproval, http.StatusForbidden)
	assertData("closed", false)

	grant, source = claim()
	controller.post(path, formFor(controller, "approve", source), http.StatusSeeOther)
	signed[wire.EmptyRequest](t, hostDevice, http.MethodPost, wire.OrganizationGrantRevokePath,
		wire.OrganizationGrantRevoke{OrganizationID: org, ID: grant.ID}, http.StatusOK)
	host.post(path, formFor(host, "approve", source), http.StatusNotFound)
	assertData("pending", false)

	grant, source = claim()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err := f.service.Organizations.ChangeArchive(cancelled, org, hostAccount.ID, source, "approve", ""); !errors.Is(err, context.Canceled) {
		t.Fatalf("disconnected request returned %v", err)
	}
	assertData("", false)
	controller.post(path, formFor(controller, "approve", source), http.StatusSeeOther)
	second := formFor(host, "approve", source)
	host.post(path, second, http.StatusSeeOther)
	host.post(path, second, http.StatusSeeOther)
	assertData("archived", true)
	foreign.get(foreignPath+"/"+strconv.FormatInt(source, 10), http.StatusNotFound)
	page := reviewer.get(detail(), http.StatusOK)
	if !strings.Contains(page.body, grant.ID) || !strings.Contains(page.body, "/activity?from=") || page.header.Get("Cache-Control") != "no-store" {
		t.Fatal("review does not expose verifiable source with no-store")
	}

	var sealedKey, payload []byte
	if err := f.db.QueryRow(`SELECT sealed_key,payload FROM organization_event_archive WHERE organization_id=? AND source_id=?`, org, source).
		Scan(&sealedKey, &payload); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(payload, []byte(grant.ID)) {
		t.Fatal("excerpt persisted in cleartext")
	}
	if _, err := f.ring.Cipher.Open(sealedKey, secret.OrganizationArchiveAAD(strconv.FormatInt(source, 10), other)); err == nil {
		t.Fatal("foreign tenant unwrapped the item key")
	}
	nextCipher, err := secret.New([32]byte{28})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Transaction(ctx, f.db, func(tx *sql.Tx) error {
		return organizations.RewrapArchive(ctx, tx, f.ring.Cipher, nextCipher)
	}); err != nil {
		t.Fatal(err)
	}
	rotated := *f.service.Organizations
	rotated.Cipher = nextCipher
	if _, err := rotated.ReadArchive(ctx, org, reviewerAccount.ID, source); err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow(`SELECT sealed_key FROM organization_event_archive WHERE organization_id=? AND source_id=?`, org, source).
		Scan(&sealedKey); err != nil {
		t.Fatal(err)
	}

	ticket, err := auth.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO helpdesk_tickets(id,organization_id,requester,technician,subject,created_at,sla_seconds,due_at)
		VALUES(?,?,?,?, 'Synthetic archive ticket',?,60,?+60)`, ticket, org, hostAccount.ID, controllerAccount.ID, f.now.Load(), f.now.Load()); err != nil {
		t.Fatal(err)
	}
	ticketPath := base + "/helpdesk/" + ticket
	if strings.Contains(reviewer.get(ticketPath, http.StatusOK).body, detail()) {
		t.Fatal("unconfirmed excerpt appeared on the ticket")
	}
	unreviewed := formFor(controller, "confirm", source)
	unreviewed.Set("ticket", ticket)
	controller.post(path, unreviewed, http.StatusNotFound)
	confirm := organizationForm(t, page.body, "confirm")
	confirm.Set("ticket", ticket)
	reviewer.post(path, confirm, http.StatusSeeOther)
	if !strings.Contains(reviewer.get(ticketPath, http.StatusOK).body, detail()) {
		t.Fatal("reviewed excerpt missing on the ticket")
	}
	role := organizationCommand(t, "set-role", org, reviewerAccount.ID)
	role.Role = wire.OrganizationMember
	organizationWrite(t, hostDevice, role)
	reviewer.get(detail(), http.StatusForbidden)

	var seq int
	var name, dataFile string
	if err := f.db.QueryRow("PRAGMA database_list").Scan(&seq, &name, &dataFile); err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "sanitized.db")
	verify := func(context.Context, *sql.DB) error { return nil }
	if err := store.Backup(ctx, filepath.Dir(dataFile), backup, verify); err != nil {
		t.Fatal(err)
	}
	backupBytes, err := os.ReadFile(backup)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(backupBytes, payload) || bytes.Contains(backupBytes, sealedKey) {
		t.Fatal("published backup retained archive data")
	}
	// Simulate an unsanitized snapshot copied by an operator.
	rawBackup := filepath.Join(t.TempDir(), "unfiltered.db")
	if _, err := f.db.Exec("VACUUM INTO ?", rawBackup); err != nil {
		t.Fatal(err)
	}
	restoreDir := t.TempDir()
	if err := store.Restore(ctx, restoreDir, rawBackup, verify); err != nil {
		t.Fatal(err)
	}
	restored, err := store.Open(ctx, restoreDir, false)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var archiveRows int
	if err := restored.QueryRow("SELECT count(*) FROM organization_event_archive").Scan(&archiveRows); err != nil || archiveRows != 0 {
		t.Fatalf("restore resurrected archive data: %d %v", archiveRows, err)
	}
	restoredArchive := rotated
	restoredArchive.DB = restored
	if err := restoredArchive.ChangeArchive(ctx, org, hostAccount.ID, source, "approve", ""); err == nil {
		t.Fatal("restored grant accepted consent replay")
	}
	assertData("archived", true)
	host.post(path, formFor(host, "revoke", source), http.StatusSeeOther)
	assertData("closed", false)
	host.get(detail(), http.StatusNotFound)
	if strings.Contains(host.get(ticketPath, http.StatusOK).body, detail()) {
		t.Fatal("withdrawal left a ticket reference")
	}

	_, source = claim()
	if _, err := f.db.Exec(`WITH RECURSIVE sample(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM sample WHERE n<100)
		INSERT INTO audit(at,actor_kind,actor_id,action,target,ip,detail_json,organization_id,outcome)
		SELECT ?,'account','fixture','fixture.archive-quota','','','{}',?,'ok' FROM sample`, f.now.Load(), org); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`INSERT INTO organization_event_archive(organization_id,source_id,controller,host,expires_at)
		SELECT organization_id,id,?,?,? FROM audit WHERE action='fixture.archive-quota'`,
		controllerAccount.ID, hostAccount.ID, f.now.Load()+1); err != nil {
		t.Fatal(err)
	}
	retry := formFor(controller, "approve", source)
	controller.post(path, retry, http.StatusConflict)
	assertData("", false)
	f.now.Add(2)
	if err := retention.Sweep(ctx, f.db, f.clock()); err != nil {
		t.Fatal(err)
	}
	controller.post(path, retry, http.StatusSeeOther)
	host.post(path, formFor(host, "approve", source), http.StatusSeeOther)
	assertData("archived", true)
	f.now.Add(30 * 86400)
	if _, err := f.service.Organizations.ReadArchive(ctx, org, hostAccount.ID, source); err == nil {
		t.Fatal("expired archive was readable before retention sweep")
	}
	if err := retention.Sweep(ctx, f.db, f.clock()); err != nil {
		t.Fatal(err)
	}
	assertData("", false)
	f.assertLogSafe(syntheticClip, grant.Token)
	t.Log("Loopback validation covered dual notice, no media ingress, withdrawal, tenant isolation, key rotation, snapshot exclusion, restore, quota retry and expiry.")
}
