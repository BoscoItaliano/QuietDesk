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

func TestOrganizationTeamDirectoryAndRoute(t *testing.T) {
	f := newFixture(t, false)
	_, host := organizationFixtureAccount(t, f, "team-directory-host", "user")
	member, viewer := organizationFixtureAccount(t, f, "team-directory-viewer", "user")
	org := organizationCreate(t, host, "Team route")
	other := organizationCreate(t, host, "Other team")
	otherHost := f.device()
	otherHost.Device.Name = host.Device.Name
	f.logIn(otherHost, "team-directory-host")
	otherMachine := organizationBind(t, f, otherHost)
	organizationWrite(t, otherHost, organizationCommand(t, "assign-machine", other, otherMachine))
	machine := organizationBind(t, f, host)
	organizationWrite(t, host, organizationCommand(t, "assign-machine", org, machine))
	code, _ := organizationInvite(t, host, org)
	organizationWrite(t, viewer, organizationAccept(t, code))
	otherCode, _ := organizationInvite(t, host, other)
	organizationWrite(t, viewer, organizationAccept(t, otherCode))

	report := hostReport()
	report.Caps = append(report.Caps, wire.OrganizationHostCapability, wire.OrganizationPolicyCapability)
	report.AccountDirect = true
	report.LAN = []string{"192.168.44.12"}
	publishPresence(t, host, report)
	otherReport := report
	otherReport.LAN = []string{"192.168.44.13"}
	publishPresence(t, otherHost, otherReport)
	ref := wire.OrganizationDeviceReference{OrganizationID: org, MachineID: machine}
	page := organizationList(t, viewer, org, "team-devices", "")
	if len(page.Entries) != 1 || page.Entries[0].ID != machine || page.Entries[0].OwnerName == "" || page.Entries[0].DesktopAccess != "denied" {
		t.Fatalf("unexpected member directory: %+v", page.Entries)
	}
	fail(t, viewer, http.MethodPost, wire.OrganizationRoutePath, ref, wire.CodeDenied)
	fail(t, host, http.MethodPost, wire.OrganizationRoutePath,
		wire.OrganizationDeviceReference{OrganizationID: other, MachineID: machine}, wire.CodeNotFound)
	role := organizationCommand(t, "set-role", org, member.ID)
	role.Role = wire.OrganizationAdmin
	organizationWrite(t, host, role)
	otherRole := organizationCommand(t, "set-role", other, member.ID)
	otherRole.Role = wire.OrganizationAdmin
	organizationWrite(t, host, otherRole)
	policy := wire.OrganizationPolicyWrite{OrganizationID: org, TargetID: org, Scope: "organization",
		Profile: &wire.OrganizationPermissionProfile{DenyControl: true}}
	signed[wire.OrganizationPolicyWritten](t, host, http.MethodPost, wire.OrganizationPolicyWritePath, policy, http.StatusOK)
	page = organizationList(t, viewer, org, "team-devices", "")
	if len(page.Entries) != 1 || page.Entries[0].DesktopAccess != "view" {
		t.Fatalf("control denial missing from directory: %+v", page.Entries)
	}
	route := signed[wire.OrganizationRoute](t, viewer, http.MethodPost, wire.OrganizationRoutePath, ref, http.StatusOK)
	if route.Device.UUID != host.Device.UUID || route.Port != 5908 || len(route.LAN) != 1 || route.LAN[0] != report.LAN[0] {
		t.Fatalf("unexpected team route: %+v", route)
	}
	otherRef := wire.OrganizationDeviceReference{OrganizationID: other, MachineID: otherMachine}
	otherRoute := signed[wire.OrganizationRoute](t, viewer, http.MethodPost, wire.OrganizationRoutePath, otherRef, http.StatusOK)
	if otherRoute.Device.Name != route.Device.Name || otherRoute.Device.UUID != otherHost.Device.UUID ||
		len(otherRoute.LAN) != 1 || otherRoute.LAN[0] != otherReport.LAN[0] {
		t.Fatalf("same-name second device routed incorrectly: %+v", otherRoute)
	}
	issue := wire.OrganizationGrantIssue{OrganizationID: org, MachineID: machine, Action: wire.OrganizationDesktopAction, ExpectedAudience: otherHost.Device.UUID}
	fail(t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeDenied)
	issue.ExpectedAudience = route.Device.UUID
	grant := signed[wire.OrganizationGrant](t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, http.StatusOK)
	claim := wire.OrganizationGrantCheck{Action: issue.Action, Token: grant.Token, SubjectAccount: member.ID,
		SubjectDevice: viewer.Device.UUID, PolicyCapability: wire.OrganizationPolicyCapability}
	lease := signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath, claim, http.StatusOK)
	if lease.Policy == nil || !lease.Policy.DenyControl {
		t.Fatal("directory view-only claim did not enforce control denial")
	}
	organizationWrite(t, viewer, organizationCommand(t, "leave", org, ""))
	fail(t, viewer, http.MethodPost, wire.OrganizationListPath, wire.OrganizationListRequest{OrganizationID: org, View: "team-devices"}, wire.CodeNotFound)
	fail(t, viewer, http.MethodPost, wire.OrganizationRoutePath, ref, wire.CodeNotFound)
	signed[wire.OrganizationRoute](t, viewer, http.MethodPost, wire.OrganizationRoutePath, otherRef, http.StatusOK)
	claim.ID, claim.Token, claim.SubjectAccount, claim.SubjectDevice = grant.ID, "", "", ""
	fail(t, host, http.MethodPost, wire.OrganizationGrantCheckPath, claim, wire.CodeDenied)
}
