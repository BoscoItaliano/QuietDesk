package server

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"quietdesk/account/wire"
)

func organizationForm(t *testing.T, page, action string) url.Values {
	t.Helper()
	button := `name="action" value="` + action + `"`
	for _, form := range regexp.MustCompile(`(?s)<form\b.*?</form>`).FindAllString(page, -1) {
		if !strings.Contains(form, button) {
			continue
		}
		values := url.Values{"action": {action}}
		for _, field := range regexp.MustCompile(`<input type="hidden" name="([^"]+)" value="([^"]*)"`).FindAllStringSubmatch(form, -1) {
			values.Set(field[1], html.UnescapeString(field[2]))
		}
		return values
	}
	t.Fatalf("missing form for %s", action)
	return nil
}

func TestOrganizationWebManagement(t *testing.T) {
	f := newFixture(t, false)
	ownerAccount, native := organizationFixtureAccount(t, f, "web-org-owner", "user")
	organizationFixtureAccount(t, f, "web-org-member", "user")
	organizationFixtureAccount(t, f, "web-org-admin", "admin")
	machine := organizationBind(t, f, native)
	owner, member, admin := newBrowser(f), newBrowser(f), newBrowser(f)
	const home = "/me/organizations"
	owner.get(home, http.StatusSeeOther)
	owner.login("web-org-owner", syntheticPass, "")
	member.login("web-org-member", syntheticPass, "")
	admin.login("web-org-admin", syntheticPass, "")
	homePage := owner.get(home, http.StatusOK).body
	create := organizationForm(t, homePage, "create")
	create.Set("name", "Synthetic Team")
	owner.post(home, url.Values{"action": {"create"}}, http.StatusForbidden)
	landing := owner.post(home, create, http.StatusSeeOther).header.Get("Location")
	parsed, err := url.Parse(landing)
	if err != nil || !strings.HasPrefix(parsed.Path, home+"/") {
		t.Fatalf("create response redirect: %v (%v)", parsed, err)
	}
	org := parsed.Path
	machines, groups, people, invites := org+"?view=machines", org+"?view=groups", org+"?view=members", org+"?view=invites"
	if body := owner.get(landing, http.StatusOK).body; !strings.Contains(body, "Synthetic Team") || !strings.Contains(body, "操作已保存") {
		t.Fatal("new organization or success feedback missing")
	}
	admin.get(machines, http.StatusNotFound)
	owner.get("/admin", http.StatusForbidden)
	owner.get("/me/devices", http.StatusOK)
	addMachine := org + "?view=personal-machines"
	add := organizationForm(t, owner.get(addMachine, http.StatusOK).body, "assign-machine")
	if add.Get("target") != machine {
		t.Fatal("personal machine form did not carry the real machine ID")
	}
	owner.post(addMachine, add, http.StatusSeeOther)
	group := organizationForm(t, owner.get(groups, http.StatusOK).body, "create-group")
	group.Set("name", "Support desks")
	owner.post(groups, group, http.StatusSeeOther)
	picker := groups + "&machine=" + machine
	pickerPage := owner.get(picker, http.StatusOK).body
	move := organizationForm(t, pickerPage, "move-machine")
	move.Set("group", hidden(t, pickerPage, "group"))
	owner.post(picker, move, http.StatusSeeOther)
	if body := owner.get(machines, http.StatusOK).body; !strings.Contains(body, "Support desks") {
		t.Fatal("machine group missing from organization inventory")
	}

	deployment := org + "?view=deployment"
	issue := organizationForm(t, owner.get(deployment, http.StatusOK).body, "issue-deployment-invite")
	issue.Set("group", move.Get("group"))
	issue.Set("target", ownerAccount.ID)
	issue.Set("uses", "2")
	issue.Set("minutes", "30")
	deploymentCode := issue.Get("code")
	issued := owner.post(deployment, issue, http.StatusOK)
	if !strings.Contains(issued.body, deploymentCode) || issued.header.Get("Cache-Control") != "no-store" {
		t.Fatal("deployment invitation did not render privately")
	}
	history := owner.get(deployment, http.StatusOK).body
	if strings.Contains(history, deploymentCode) || !strings.Contains(history, "Support desks") {
		t.Fatal("deployment invitation history lacks its target or disclosed the code")
	}
	owner.post(deployment, organizationForm(t, history, "revoke-deployment-invite"), http.StatusSeeOther)
	if history = owner.get(deployment, http.StatusOK).body; !strings.Contains(history, "已撤销") {
		t.Fatal("deployment history did not update after revocation")
	}

	invitePage := owner.get(invites, http.StatusOK).body
	invite := organizationForm(t, invitePage, "issue-invite")
	code := invite.Get("code")
	generated := owner.post(invites, invite, http.StatusOK)
	if code == "" || !strings.Contains(generated.body, code) || generated.header.Get("Cache-Control") != "no-store" {
		t.Fatal("issued invitation was not displayed on a private, uncached page")
	}
	if body := owner.get(invites, http.StatusOK).body; strings.Contains(body, code) {
		t.Fatal("invite history disclosed the previously generated code")
	}
	accept := organizationForm(t, member.get(home, http.StatusOK).body, "accept")
	accept.Set("code", code)
	member.post(home, accept, http.StatusSeeOther)
	member.get(machines, http.StatusOK)
	member.get(invites, http.StatusForbidden)
	member.get(deployment, http.StatusForbidden)
	memberPage := member.get(people, http.StatusOK).body
	if strings.Contains(memberPage, `value="transfer"`) || !strings.Contains(memberPage, `value="leave"`) {
		t.Fatal("wrong member actions appeared")
	}
	ownerPage := owner.get(people, http.StatusOK).body
	if strings.Contains(ownerPage, `value="leave"`) {
		t.Fatal("owner was offered an impossible action")
	}
	transfer := organizationForm(t, ownerPage, "transfer")
	owner.post(people, transfer, http.StatusSeeOther)
	owner.post(people, transfer, http.StatusSeeOther)
	afterTransfer := owner.get(people, http.StatusOK).body
	owner.post(people, organizationForm(t, afterTransfer, "leave"), http.StatusSeeOther)
	owner.get(machines, http.StatusNotFound)
	if got := organizationList(t, native, "", "organizations", ""); len(got.Entries) != 0 {
		t.Fatal("web affiliation differed from the signed API")
	}
	f.assertLogSafe(code, deploymentCode)
}

func TestOrganizationWebAccountDeletion(t *testing.T) {
	f := newFixture(t, false)
	owner, native := organizationFixtureAccount(t, f, "web-org-deleted", "user")
	organizationFixtureAccount(t, f, "web-org-root", "superadmin")
	org := organizationCreate(t, native, "Removed on account deletion")
	browser := newBrowser(f)
	browser.login("web-org-root", syntheticPass, "")
	path := "/admin/accounts/" + owner.ID
	page := browser.get(path, http.StatusOK).body
	if !strings.Contains(page, "删除前可由所有者移交组织") {
		t.Fatal("organization deletion impact missing from account management")
	}
	browser.post(path, url.Values{"csrf": {hidden(t, page, "csrf")}, "action": {"delete"}}, http.StatusSeeOther)
	fail(t, native, http.MethodPost, wire.OrganizationListPath,
		wire.OrganizationListRequest{OrganizationID: org, View: "machines"}, wire.CodeDeviceRevoked)
}
