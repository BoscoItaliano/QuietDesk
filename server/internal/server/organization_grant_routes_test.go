package server

import (
	"net/http"
	"testing"

	"quietdesk/account/wire"
)

func TestOrganizationGrantSignedRoutes(t *testing.T) {
	f := newFixture(t, false)
	_, host := organizationFixtureAccount(t, f, "grant-host", "user")
	member, viewer := organizationFixtureAccount(t, f, "grant-viewer", "user")
	_, outsider := organizationFixtureAccount(t, f, "grant-outsider", "admin")
	org := organizationCreate(t, host, "Grant fixture")
	machine := organizationBind(t, f, host)
	organizationWrite(t, host, organizationCommand(t, "assign-machine", org, machine))
	code, _ := organizationInvite(t, host, org)
	organizationWrite(t, viewer, organizationAccept(t, code))
	issue := wire.OrganizationGrantIssue{OrganizationID: org, MachineID: machine, Action: wire.OrganizationDesktopAction}
	fail(t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeDenied)
	role := organizationCommand(t, "set-role", org, member.ID)
	role.Role = wire.OrganizationAdmin
	organizationWrite(t, host, role)
	g := signed[wire.OrganizationGrant](t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, http.StatusOK)
	if g.Audience != host.Device.UUID || g.ExpiresAt == 0 {
		t.Fatal("issue returned the wrong audience or expiration")
	}
	claim := wire.OrganizationGrantCheck{Token: g.Token, SubjectAccount: member.ID, SubjectDevice: viewer.Device.UUID, Action: issue.Action}
	lease := signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath, claim, http.StatusOK)
	if lease.ID != g.ID || lease.ExpiresAt != g.ExpiresAt {
		t.Fatal("claim changed the grant identity or expiration")
	}
	revoke := wire.OrganizationGrantRevoke{OrganizationID: org, ID: g.ID}
	fail(t, outsider, http.MethodPost, wire.OrganizationGrantRevokePath, revoke, wire.CodeNotFound)
	for range 2 {
		signed[wire.EmptyRequest](t, host, http.MethodPost, wire.OrganizationGrantRevokePath, revoke, http.StatusOK)
	}
	fail(t, host, http.MethodPost, wire.OrganizationGrantCheckPath, wire.OrganizationGrantCheck{ID: g.ID, Action: issue.Action}, wire.CodeDenied)
	finish := wire.OrganizationGrantEnd{ID: g.ID}
	fail(t, viewer, http.MethodPost, wire.OrganizationGrantEndPath, finish, wire.CodeDenied)
	for range 2 {
		signed[wire.EmptyRequest](t, host, http.MethodPost, wire.OrganizationGrantEndPath, finish, http.StatusOK)
	}
	var ended int
	if err := f.db.QueryRow(`SELECT count(*) FROM audit WHERE organization_id=? AND correlation_id=?
		AND organization_resource=? AND action='organization.session.ended'`, org, g.ID, machine).Scan(&ended); err != nil || ended != 1 {
		t.Fatalf("duplicate or uncorrelated session end: %d, %v", ended, err)
	}
}
