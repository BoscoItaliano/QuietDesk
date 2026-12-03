package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
)

func TestOrganizationDelegatedAccess(t *testing.T) {
	f := newFixture(t, false)
	owner, host := organizationFixtureAccount(t, f, "access-owner", "user")
	tech, viewer := organizationFixtureAccount(t, f, "access-tech", "user")
	_, otherHost := organizationFixtureAccount(t, f, "access-other", "user")
	wrongDevice := f.device()
	f.logIn(wrongDevice, "access-tech")
	org := organizationCreate(t, host, "Synthetic Customer A")
	other := organizationCreate(t, otherHost, "Synthetic Customer B")
	groupReq := organizationCommand(t, "create-group", org, "")
	groupReq.Name = "Support"
	group := organizationWrite(t, host, groupReq)
	machine := organizationBind(t, f, host)
	assignment := organizationCommand(t, "assign-machine", org, machine)
	organizationWrite(t, host, assignment)
	move := organizationCommand(t, "move-machine", org, machine)
	move.GroupID = group
	organizationWrite(t, host, move)
	otherMachine := organizationBind(t, f, otherHost)
	organizationWrite(t, otherHost, organizationCommand(t, "assign-machine", other, otherMachine))
	// The target is bound but offline until its signed presence report is sent.
	policy := signed[wire.OrganizationPolicyWritten](t, host, http.MethodPost, wire.OrganizationPolicyWritePath,
		wire.OrganizationPolicyWrite{OrganizationID: org, TargetID: group, Scope: "group",
			Profile: &wire.OrganizationPermissionProfile{DenyControl: true, RequireWatermark: true}}, http.StatusOK)

	admin, technician := newBrowser(f), newBrowser(f)
	admin.login("access-owner", syntheticPass, "")
	technician.login("access-tech", syntheticPass, "")
	path := "/me/organizations/" + org + "?view=access"
	otherPath := "/me/organizations/" + other + "?view=access"
	technician.get(otherPath, http.StatusNotFound)
	form := organizationForm(t, admin.get(path, http.StatusOK).body, "delegate")
	form.Set("group", group)
	form.Set("account", tech.ID)
	form.Set("device", viewer.Device.UUID)
	form.Set("source", "127.0.0.0/8")
	form.Set("end", f.clock().Add(time.Hour).UTC().Format("2006-01-02T15:04"))
	admin.post(path, form, http.StatusSeeOther)

	adminActor := auth.Actor{AccountID: owner.ID}
	svc := f.service.Organizations
	read := func() organizations.AccessPage {
		t.Helper()
		page, err := svc.ReadAccess(t.Context(), adminActor, org, "", "")
		if err != nil || len(page.Delegations) != 1 {
			t.Fatalf("read delegated access: %+v, %v", page, err)
		}
		return page
	}
	delegation := read().Delegations[0]
	index := technician.get("/me/organizations", http.StatusOK).body
	if !strings.Contains(index, "Synthetic Customer A") || strings.Contains(index, "Synthetic Customer B") {
		t.Fatal("organization switcher did not isolate the delegated customer")
	}
	if page := organizationList(t, viewer, org, "team-devices", ""); len(page.Entries) != 1 ||
		page.Entries[0].ID != machine || page.Entries[0].Custodian != "" || page.Entries[0].DesktopAccess != "denied" {
		t.Fatalf("unexpected scoped directory: %+v", page)
	}
	fail(t, viewer, http.MethodPost, wire.OrganizationListPath, wire.OrganizationListRequest{OrganizationID: other, View: "team-devices"}, wire.CodeNotFound)
	fail(t, viewer, http.MethodPost, wire.OrganizationListPath, wire.OrganizationListRequest{OrganizationID: org, View: "members"}, wire.CodeNotFound)
	requestAccess := func() {
		t.Helper()
		form := organizationForm(t, technician.get(path, http.StatusOK).body, "request")
		form.Set("delegation", delegation.ID)
		form.Set("machine", otherMachine)
		form.Set("minutes", "1")
		technician.post(path, form, http.StatusForbidden)
		form.Set("machine", machine)
		technician.post(path, form, http.StatusSeeOther)
	}
	requestAccess()
	approval := read().Requests[0]
	if page := admin.get(path, http.StatusOK).body; !strings.Contains(page, "待复核") || !strings.Contains(page, machine) {
		t.Fatal("review page lacks target or decision status")
	}
	stolen := url.Values{"csrf": {organizationForm(t, technician.get(path, http.StatusOK).body, "request").Get("csrf")},
		"approval": {approval.ID}, "action": {"approved"}}
	technician.post(path, stolen, http.StatusNotFound)
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- svc.ReviewAccess(t.Context(), adminActor, org, approval.ID, "approved") }()
	}
	succeeded := 0
	for range 2 {
		if err := <-results; err == nil {
			succeeded++
		} else if failure, ok := err.(auth.Failure); !ok || failure.Response.Error.Code != wire.CodeOrganizationConflict {
			t.Fatalf("unexpected concurrent review failure: %v", err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("committed reviews = %d", succeeded)
	}

	ref := wire.OrganizationDeviceReference{OrganizationID: org, MachineID: machine}
	fail(t, viewer, http.MethodPost, wire.OrganizationRoutePath, ref, wire.CodeOrganizationPolicyUnsupported)
	report := hostReport()
	report.Caps = append(report.Caps, wire.OrganizationHostCapability, wire.OrganizationPolicyCapability, wire.ManagedHostAccessCapability)
	report.Sharing, report.AccountDirect = false, false
	publishPresence(t, host, report)
	fail(t, viewer, http.MethodPost, wire.OrganizationRoutePath, ref, wire.CodeNoRoute)
	report.Sharing, report.AccountDirect, report.LAN = true, true, []string{"192.0.2.23"}
	publishPresence(t, host, report)
	route := signed[wire.OrganizationRoute](t, viewer, http.MethodPost, wire.OrganizationRoutePath, ref, http.StatusOK)
	issue := wire.OrganizationGrantIssue{OrganizationID: org, MachineID: machine, ExpectedAudience: route.Device.UUID, Action: wire.OrganizationDesktopAction}
	_, err := svc.IssueGrant(t.Context(), auth.Actor{AccountID: tech.ID, DeviceUUID: viewer.Device.UUID, IP: "203.0.113.21"}, issue)
	if err == nil {
		t.Fatal("wrong ingress source obtained a grant")
	}
	fail(t, wrongDevice, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeDenied)
	grant := signed[wire.OrganizationGrant](t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, http.StatusOK)
	if grant.ExpiresAt != approval.ExpiresAt {
		t.Fatal("lease exceeded approval deadline")
	}
	fail(t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeDenied)
	claim := wire.OrganizationGrantCheck{Token: grant.Token, SubjectAccount: tech.ID, SubjectDevice: viewer.Device.UUID,
		Action: issue.Action, PolicyCapability: wire.OrganizationPolicyCapability}
	lease := signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath, claim, http.StatusOK)
	if lease.Policy == nil || !lease.Policy.DenyControl || !lease.Policy.RequireWatermark || lease.Policy.Sources[0].Version != policy.Revision {
		t.Fatalf("lease lost mandatory policy: %+v", lease.Policy)
	}
	check := wire.OrganizationGrantCheck{ID: grant.ID, Action: issue.Action, PolicyCapability: wire.OrganizationPolicyCapability}
	admin.post(path, organizationForm(t, admin.get(path, http.StatusOK).body, "revoked"), http.StatusSeeOther)
	fail(t, host, http.MethodPost, wire.OrganizationGrantCheckPath, check, wire.CodeDenied)

	admin.post(path, organizationForm(t, admin.get(path, http.StatusOK).body, "require-host-access"), http.StatusSeeOther)
	requestAccess()
	for _, p := range read().Requests {
		if p.State == "pending" {
			approval = p
		}
	}
	if err := svc.ReviewAccess(t.Context(), adminActor, org, approval.ID, "approved"); err != nil {
		t.Fatal(err)
	}
	grant = signed[wire.OrganizationGrant](t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, http.StatusOK)
	claim.Token = grant.Token
	signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath, claim, http.StatusOK)
	check.ID = grant.ID
	f.now.Store(grant.ExpiresAt)
	fail(t, host, http.MethodPost, wire.OrganizationGrantCheckPath, check, wire.CodeDenied)
	// Restore account login after disabling. The customer's delegation stays revoked.
	for _, status := range []string{"disabled", "active"} {
		if _, err := f.db.Exec("UPDATE accounts SET status=? WHERE id=?", status, tech.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := svc.ReadAccess(t.Context(), auth.Actor{AccountID: tech.ID}, org, "", ""); err == nil {
		t.Fatal("offboarded account regained the delegation after reactivation")
	}
	if !read().Delegations[0].Revoked {
		t.Fatal("account offboarding did not irreversibly revoke the delegation")
	}
	f.assertLogSafe(grant.Token, form.Get("source"))
	var leaks int
	if err := f.db.QueryRow(`SELECT count(*) FROM audit WHERE organization_id=? AND
		(action LIKE 'organization.access.%' OR action IN ('organization.grant.issued','organization.grant.claimed'))
		AND (ip<>'' OR detail_json LIKE '%127.0.0.0%' OR detail_json LIKE '%'||?||'%')`, org, grant.Token).Scan(&leaks); err != nil || leaks != 0 {
		t.Fatalf("access audit included source or token: count=%d err=%v", leaks, err)
	}
}

func TestOrganizationManagedHostAccess(t *testing.T) {
	f := newFixture(t, false)
	_, host := organizationFixtureAccount(t, f, "managed-host", "user")
	member, viewer := organizationFixtureAccount(t, f, "managed-admin", "user")
	personal := f.device()
	f.logIn(personal, "managed-host")
	org := organizationCreate(t, host, "Synthetic strict customer")
	machine := organizationBind(t, f, host)
	organizationWrite(t, host, organizationCommand(t, "assign-machine", org, machine))
	code, _ := organizationInvite(t, host, org)
	organizationWrite(t, viewer, organizationAccept(t, code))
	role := organizationCommand(t, "set-role", org, member.ID)
	role.Role = wire.OrganizationAdmin
	organizationWrite(t, host, role)
	admin := newBrowser(f)
	admin.login("managed-host", syntheticPass, "")
	path := "/me/organizations/" + org + "?view=access"
	enable := func(want int) {
		t.Helper()
		admin.post(path, organizationForm(t, admin.get(path, http.StatusOK).body, "require-host-access"), want)
	}
	enable(http.StatusForbidden)
	report := hostReport()
	report.Caps = append(report.Caps, wire.ManagedHostAccessCapability, wire.OrganizationHostCapability, wire.OrganizationPolicyCapability)
	publishPresence(t, host, report)
	issue := wire.OrganizationGrantIssue{OrganizationID: org, MachineID: machine, Action: wire.OrganizationDesktopAction}
	old := signed[wire.OrganizationGrant](t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, http.StatusOK)
	signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath,
		wire.OrganizationGrantCheck{Token: old.Token, SubjectAccount: member.ID, SubjectDevice: viewer.Device.UUID,
			Action: issue.Action}, http.StatusOK)
	enable(http.StatusSeeOther)
	fail(t, host, http.MethodPost, wire.OrganizationGrantCheckPath,
		wire.OrganizationGrantCheck{ID: old.ID, Action: issue.Action}, wire.CodeDenied)
	fail(t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeDenied)
	policy := signed[wire.ManagedHostAccess](t, host, http.MethodPost, wire.ManagedHostAccessPath, wire.EmptyRequest{}, http.StatusOK)
	if !policy.Required || policy.Detached || policy.OrganizationID != org || policy.Revision < 1 {
		t.Fatalf("signed host policy: %+v", policy)
	}
	policy = signed[wire.ManagedHostAccess](t, personal, http.MethodPost, wire.ManagedHostAccessPath, wire.EmptyRequest{}, http.StatusOK)
	if policy != (wire.ManagedHostAccess{}) {
		t.Fatalf("another device of the same account was affected: %+v", policy)
	}
	organizationWrite(t, host, organizationCommand(t, "release-machine", org, machine))
	policy = signed[wire.ManagedHostAccess](t, host, http.MethodPost, wire.ManagedHostAccessPath, wire.EmptyRequest{}, http.StatusOK)
	if !policy.Detached || policy.OrganizationID != "" {
		t.Fatalf("released installation fell back to personal access: %+v", policy)
	}
}

func TestOrganizationWindowsHostBlocksStrictActivation(t *testing.T) {
	f := newFixture(t, false)
	f.create("windows-host")
	host := f.device()
	host.Device.Platform = "windows"
	host.Device.Caps = []string{"host", "viewer", "qdax1", "scope-full1", "org-grant1", "org-view-only1", "public-nodes1"}
	f.logIn(host, "windows-host")
	org := organizationCreate(t, host, "Synthetic Windows host")
	machine := organizationBind(t, f, host)
	assignment := organizationCommand(t, "assign-machine", org, machine)
	organizationWrite(t, host, assignment)
	report := hostReport()
	report.Caps = host.Device.Caps
	publishPresence(t, host, report)

	policy := signed[wire.ManagedHostAccess](t, host, http.MethodPost, wire.ManagedHostAccessPath, wire.EmptyRequest{}, http.StatusOK)
	if policy.Required || policy.Detached || policy.OrganizationID != org {
		t.Fatalf("default host policy: %+v", policy)
	}
	admin := newBrowser(f)
	admin.login("windows-host", syntheticPass, "")
	path := "/me/organizations/" + org + "?view=access"
	admin.post(path, organizationForm(t, admin.get(path, http.StatusOK).body, "require-host-access"), http.StatusForbidden)

	organizationWrite(t, host, organizationCommand(t, "release-machine", org, machine))
	admin.post(path, organizationForm(t, admin.get(path, http.StatusOK).body, "require-host-access"), http.StatusSeeOther)
	fail(t, host, http.MethodPost, wire.OrganizationWritePath,
		organizationCommand(t, "assign-machine", org, machine), wire.CodeOrganizationPolicyUnsupported)
}
