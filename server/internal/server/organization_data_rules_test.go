package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
)

func TestOrganizationDataRulesRequireVerifiedDesktopAndCompatibleHost(t *testing.T) {
	f := newFixture(t, false)
	owner, host := organizationFixtureAccount(t, f, "rules-owner", "user")
	viewer, legacyViewer := f.device(), f.device()
	f.logIn(viewer, owner.Username)
	f.logIn(legacyViewer, owner.Username)
	_, outside := organizationFixtureAccount(t, f, "rules-outside", "user")
	org := organizationCreate(t, host, "Synthetic restrictions")
	machine := organizationBind(t, f, host)
	organizationWrite(t, host, organizationCommand(t, "assign-machine", org, machine))

	b := newBrowser(f)
	b.login(owner.Username, syntheticPass, "")
	path := "/me/organizations/" + org + "?view=access"
	secret, err := auth.NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	key, err := auth.DecodeTOTPSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	recovery, err := f.service.Accounts.EnableTOTP(t.Context(), owner.ID, secret, auth.TOTPAt(key, f.clock()))
	if err != nil {
		t.Fatal(err)
	}
	nextCode := func() string {
		f.now.Add(auth.TOTPPeriod)
		return auth.TOTPAt(key, f.clock())
	}
	factor := nextCode()
	save := organizationForm(t, b.get(path, http.StatusOK).body, "save-data-rules")
	save.Set("verifyViewer", "on")
	save.Set("filesToViewer", "on")
	save.Set("clipboardToHost", "on")
	save.Set("recording", "on")
	save.Set("totp", factor)
	b.post(path, save, http.StatusForbidden)

	caps, err := json.Marshal([]string{wire.OrganizationHostCapability, wire.OrganizationPolicyCapability,
		wire.ManagedHostAccessCapability, wire.OrganizationDataRulesCapability})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE devices SET caps_json=? WHERE uuid IN (?,?)`, string(caps), host.Device.UUID, viewer.Device.UUID); err != nil {
		t.Fatal(err)
	}
	b.post(path, save, http.StatusSeeOther)
	access := signed[wire.ManagedHostAccess](t, host, http.MethodPost, wire.ManagedHostAccessPath, wire.EmptyRequest{}, http.StatusOK)
	if !access.Required || access.OrganizationID != org {
		t.Fatalf("managed host access = %+v", access)
	}

	issue := wire.OrganizationGrantIssue{OrganizationID: org, MachineID: machine, Action: wire.OrganizationDesktopAction}
	fail(t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeOrganizationPolicyUnsupported)
	issue.DataRulesCapability = wire.OrganizationDataRulesCapability
	fail(t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeDenied)
	verify := organizationForm(t, b.get(path, http.StatusOK).body, "verify-desktop")
	verify.Set("targetMachine", machine)
	verify.Set("viewerDevice", outside.Device.UUID)
	verify.Set("totp", nextCode())
	b.post(path, verify, wire.CodeDeviceRevoked.HTTPStatus())
	verify.Set("viewerDevice", viewer.Device.UUID)
	fresh := verify.Get("totp")
	verify.Set("totp", recovery[0])
	b.post(path, verify, http.StatusUnauthorized)
	verify.Set("totp", fresh)
	b.post(path, verify, http.StatusSeeOther)
	b.post(path, verify, http.StatusUnauthorized)
	fail(t, legacyViewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeOrganizationPolicyUnsupported)
	grant := signed[wire.OrganizationGrant](t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, http.StatusOK)
	fail(t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeDenied)

	check := wire.OrganizationGrantCheck{Action: wire.OrganizationDesktopAction, Token: grant.Token,
		SubjectAccount: owner.ID, SubjectDevice: viewer.Device.UUID, PolicyCapability: wire.OrganizationPolicyCapability}
	fail(t, host, http.MethodPost, wire.OrganizationGrantCheckPath, check, wire.CodeOrganizationPolicyUnsupported)
	check.DataRulesCapability = wire.OrganizationDataRulesCapability
	lease := signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath, check, http.StatusOK)
	if lease.Policy == nil || lease.Policy.DataRules == nil || *lease.Policy.DataRules != (wire.OrganizationDataRules{
		VerifyViewer: true, FilesToViewer: true, ClipboardToHost: true, Recording: true,
	}) {
		t.Fatalf("lease policy = %+v", lease.Policy)
	}
	check = wire.OrganizationGrantCheck{ID: lease.ID, Action: wire.OrganizationDesktopAction,
		PolicyCapability: wire.OrganizationPolicyCapability, DataRulesCapability: wire.OrganizationDataRulesCapability}
	signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath, check, http.StatusOK)
	save = organizationForm(t, b.get(path, http.StatusOK).body, "save-data-rules")
	save.Set("filesToHost", "on")
	save.Set("totp", nextCode())
	b.post(path, save, http.StatusSeeOther)
	fail(t, host, http.MethodPost, wire.OrganizationGrantCheckPath, check, wire.CodeDenied)
	save = organizationForm(t, b.get(path, http.StatusOK).body, "save-data-rules")
	save.Set("totp", nextCode())
	b.post(path, save, http.StatusSeeOther)

	restored := signed[wire.OrganizationGrant](t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, http.StatusOK)
	check = wire.OrganizationGrantCheck{Action: wire.OrganizationDesktopAction, Token: restored.Token,
		SubjectAccount: owner.ID, SubjectDevice: viewer.Device.UUID, PolicyCapability: wire.OrganizationPolicyCapability}
	lease = signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath, check, http.StatusOK)
	if lease.Policy == nil || lease.Policy.DataRules != nil {
		t.Fatalf("cleared lease policy = %+v", lease.Policy)
	}
}
