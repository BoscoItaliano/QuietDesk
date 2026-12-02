package server

import (
	"net/http"
	"strings"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/mail"
	"quietdesk/server/internal/presence"
)

func TestOrganizationVisitAndOffline(t *testing.T) {
	f := newFixture(t, true)
	account, host := organizationFixtureAccount(t, f, "notice-host", "user")
	viewerAccount, viewer := organizationFixtureAccount(t, f, "notice-viewer", "user")
	org := organizationCreate(t, host, "Notice fixture")
	machine := organizationBind(t, f, host)
	organizationWrite(t, host, organizationCommand(t, "assign-machine", org, machine))
	code, _ := organizationInvite(t, host, org)
	organizationWrite(t, viewer, organizationAccept(t, code))
	role := organizationCommand(t, "set-role", org, viewerAccount.ID)
	role.Role = wire.OrganizationAdmin
	organizationWrite(t, host, role)

	const email = "notice@synthetic.example"
	if _, err := f.db.Exec(`UPDATE accounts SET email=?,email_verified=1 WHERE id=?`, email, account.ID); err != nil {
		t.Fatal(err)
	}
	browser := newBrowser(f)
	browser.login("notice-host", syntheticPass, "")
	path := "/me/organizations/" + org + "/activity"
	browser.post(path, organizationForm(t, browser.get(path, http.StatusOK).body, "notice-on"), http.StatusSeeOther)

	issue := wire.OrganizationGrantIssue{OrganizationID: org, MachineID: machine, Action: wire.OrganizationDesktopAction}
	grant := signed[wire.OrganizationGrant](t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, http.StatusOK)
	claim := wire.OrganizationGrantCheck{Token: grant.Token, SubjectAccount: viewerAccount.ID, SubjectDevice: viewer.Device.UUID, Action: issue.Action}
	signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath, claim, http.StatusOK)
	fail(t, host, http.MethodPost, wire.OrganizationGrantCheckPath, claim, wire.CodeDenied)
	if err := f.service.Organizations.DeliverNotice(t.Context(), f.mail); err != nil {
		t.Fatal(err)
	}
	msg := f.mail.last(email, mail.OrganizationVisit)
	if !strings.Contains(msg, grant.ID) || !strings.Contains(msg, machine) ||
		strings.Contains(msg, grant.Token) || strings.Contains(msg, code) || strings.Contains(msg, syntheticPass) {
		t.Fatal("visit mail omitted its correlation or leaked credentials")
	}

	signed[wire.PresenceResponse](t, host, http.MethodPost, "/presence", wire.PresenceRequest{}, http.StatusOK)
	f.now.Add(int64(presence.OnlineLifetime.Seconds()) - 1)
	if err := f.service.Presence.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Organizations.DeliverNotice(t.Context(), f.mail); err != nil {
		t.Fatal(err)
	}
	if f.mail.last(email, mail.OrganizationOffline) != "" {
		t.Fatal("still-online device generated an offline mail")
	}
	f.now.Add(1)
	for range 2 {
		if err := f.service.Presence.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
		if err := f.service.Organizations.DeliverNotice(t.Context(), f.mail); err != nil {
			t.Fatal(err)
		}
	}
	if !strings.Contains(f.mail.last(email, mail.OrganizationOffline), machine) {
		t.Fatal("offline transition was not delivered")
	}
	var claimed, offline int
	if err := f.db.QueryRow(`SELECT SUM(action='organization.grant.claimed'),
		SUM(action='organization.device.offline') FROM audit WHERE organization_id=?`, org).Scan(&claimed, &offline); err != nil || claimed != 1 || offline != 1 {
		t.Fatalf("unexpected event counts: %d %d, %v", claimed, offline, err)
	}
	f.assertLogSafe(grant.Token, code)
}
