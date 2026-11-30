package server

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/config"
)

const personalLinesPagePath = "/me/lines"

func enableWebPersonalLines(b *browserFixture, allowlist string) {
	b.f.t.Helper()
	view := phaseRequest(b, "/admin/settings", url.Values{
		"action": {"personal-lines"}, "personalLines": {"on"}, "personalLineAllowlist": {allowlist},
	}, http.StatusSeeOther)
	if location := view.header.Get("Location"); location != "/admin/settings" {
		b.f.t.Fatalf("personal-line settings redirect = %q", location)
	}
}

func TestWebPersonalLineOwnershipAndWriteOnlyCredential(t *testing.T) {
	f := newFixture(t, false)
	f.now.Store(time.Date(2026, 10, 27, 10, 0, 0, 0, time.UTC).Unix())
	operator := phaseBrowser(f, phaseAccount(t, f, "line-operator", "superadmin"))
	enableWebPersonalLines(operator, "")
	ownerAccount := phaseAccount(t, f, "line-owner", "user")
	owner := phaseBrowser(f, ownerAccount)
	other := phaseBrowser(f, phaseAccount(t, f, "line-other", "user"))

	if location := newBrowser(f).get(personalLinesPagePath, http.StatusSeeOther).header.Get("Location"); location != "/login" {
		t.Fatalf("anonymous personal-line redirect = %q", location)
	}
	if body := owner.get(personalLinesPagePath+"?kind=headscale&enrollment=shared_key", http.StatusOK).body; !strings.Contains(body, `name="sharedKey" type="password"`) || !strings.Contains(body, "密钥到期时间（UTC）") {
		t.Fatal("shared key form lacks the write-only credential or expiry")
	}

	const key = "tskey-auth-kSyntheticWP32-secretForIsolatedWebCheck"
	const name = "合成专用线路"
	params := url.Values{
		"action": {"save"}, "kind": {"headscale"}, "name": {name},
		"controlURL": {"https://private-lines.example.test"}, "enrollment": {"shared_key"},
		"sharedKey": {key}, "credentialExpiresAt": {f.clock().UTC().Add(7 * 24 * time.Hour).Format("2006-01-02T15:04")},
	}
	owner.post(personalLinesPagePath, params, http.StatusForbidden)
	list, err := f.service.Lines.ListPersonal(t.Context(), ownerAccount.ID)
	if err != nil || len(list.Lines) != 0 {
		t.Fatal("unauthorized form created a personal line")
	}
	response := phaseRequest(owner, personalLinesPagePath, params, http.StatusSeeOther)
	if response.header.Get("Location") != personalLinesPagePath || strings.Contains(response.body, key) {
		t.Fatal("personal-line success did not redirect safely")
	}
	list, err = f.service.Lines.ListPersonal(t.Context(), ownerAccount.ID)
	if err != nil || len(list.Lines) != 1 {
		t.Fatal("personal line missing after valid save")
	}
	id := list.Lines[0].ID
	edit := personalLinesPagePath + "?edit=" + url.QueryEscape(id)
	for _, path := range []string{personalLinesPagePath, edit} {
		view := owner.get(path, http.StatusOK)
		if view.header.Get("Cache-Control") != "no-store" || view.header.Get("Content-Security-Policy") == "" {
			t.Fatal("personal-line page lacks console security headers")
		}
		if !strings.Contains(view.body, name) || !strings.Contains(view.body, "已配置") ||
			!strings.Contains(view.body, "2026-11-03 10:00 UTC") || !strings.Contains(view.body, "凭据即将到期") || strings.Contains(view.body, key) {
			t.Fatal("personal-line view did not show safe status and the seven-day expiry reminder")
		}
	}
	if strings.Contains(other.get(personalLinesPagePath, http.StatusOK).body, name) ||
		strings.Contains(other.get(edit, http.StatusNotFound).body, name) {
		t.Fatal("other account could read the line")
	}
	phaseRequest(other, personalLinesPagePath, url.Values{
		"action": {"save"}, "id": {id}, "accountID": {ownerAccount.ID}, "name": {"越权修改"},
		"kind": {"headscale"}, "enrollment": {"interactive"}, "controlURL": {"https://private-lines.example.test"},
	}, http.StatusNotFound)
	phaseRequest(other, personalLinesPagePath, url.Values{
		"action": {"delete"}, "id": {id}, "accountID": {ownerAccount.ID},
	}, http.StatusNotFound)

	params.Set("id", id)
	params.Set("credentialExpiresAt", "invalid")
	if view := phaseRequest(owner, personalLinesPagePath, params, http.StatusBadRequest); strings.Contains(view.body, key) ||
		!strings.Contains(view.body, "请输入有效的共享密钥到期时间") {
		t.Fatal("form error exposed the submitted credential or masked the input error")
	}
	params.Del("sharedKey")
	params.Set("credentialExpiresAt", f.clock().UTC().Add(8*24*time.Hour).Format("2006-01-02T15:04"))
	params.Set("name", "合成改名线路")
	phaseRequest(owner, personalLinesPagePath, params, http.StatusSeeOther)
	view := owner.get(personalLinesPagePath, http.StatusOK)
	if !strings.Contains(view.body, "合成改名线路") || !strings.Contains(view.body, "2026-11-04 10:00 UTC") ||
		strings.Contains(view.body, "凭据即将到期") || strings.Contains(view.body, key) {
		t.Fatal("retained-key edit or updated expiry did not appear safely")
	}

	phaseRequest(owner, personalLinesPagePath, url.Values{"action": {"disable"}, "id": {id}}, http.StatusSeeOther)
	if body := owner.get(personalLinesPagePath, http.StatusOK).body; !strings.Contains(body, "已停用") || !strings.Contains(body, `value="enable"`) {
		t.Fatal("manual disable was not reflected on the page")
	}
	phaseRequest(owner, personalLinesPagePath, url.Values{"action": {"enable"}, "id": {id}}, http.StatusSeeOther)
	list, err = f.service.Lines.ListPersonal(t.Context(), ownerAccount.ID)
	if err != nil || len(list.Lines) != 1 || !list.Lines[0].Enabled {
		t.Fatal("reactivation did not persist")
	}
	phaseRequest(owner, personalLinesPagePath, url.Values{"action": {"delete"}, "id": {id}}, http.StatusSeeOther)
	if body := owner.get(personalLinesPagePath, http.StatusOK).body; !strings.Contains(body, "暂无个人线路") || strings.Contains(body, key) {
		t.Fatal("deleted personal line remained visible")
	}
}

func TestWebPersonalLineManagedConsent(t *testing.T) {
	f := newFixture(t, false)
	operator := phaseBrowser(f, phaseAccount(t, f, "managed-operator", "superadmin"))
	enableWebPersonalLines(operator, "")
	account := phaseAccount(t, f, "managed-owner", "user")
	owner := phaseBrowser(f, account)
	form := owner.get(personalLinesPagePath+"?kind=tailscale&enrollment=managed", http.StatusOK)
	if !strings.Contains(form.body, "账号服务会持有该组网的管理凭据") ||
		!strings.Contains(form.body, `name="managedConsent" value="yes" required`) ||
		!strings.Contains(form.body, `name="clientID"`) ||
		!strings.Contains(form.body, `name="clientSecret" type="password"`) ||
		!strings.Contains(form.body, `name="tags"`) ||
		strings.Contains(form.body, `name="credentialExpiresAt"`) {
		t.Fatal("managed form lacks consent and write-only OAuth inputs")
	}
	const secret = "tskey-client-SyntheticWP32-IsolatedWebConsent"
	const clientID = "SyntheticWP32OAuthClient"
	values := url.Values{
		"action": {"save"}, "kind": {"tailscale"}, "enrollment": {"managed"}, "name": {"未确认托管"},
		"clientID": {clientID}, "clientSecret": {secret}, "tags": {"tag:synthetic-wp32"},
		"csrf": {hidden(t, form.body, "csrf")},
	}
	failed := owner.post(personalLinesPagePath, values, http.StatusBadRequest)
	if !strings.Contains(failed.body, "托管") || strings.Contains(failed.body, secret) ||
		strings.Contains(failed.body, clientID) || strings.Contains(failed.body, "tag:synthetic-wp32") {
		t.Fatal("missing consent failed to show a safe managed credential error")
	}
	list, err := f.service.Lines.ListPersonal(t.Context(), account.ID)
	if err != nil || len(list.Lines) != 0 {
		t.Fatal("managed credentials were saved without consent")
	}
}

func TestWebPersonalLinePolicyAndPermission(t *testing.T) {
	f := newFixture(t, false)
	operator := phaseBrowser(f, phaseAccount(t, f, "policy-operator", "superadmin"))
	admin := phaseBrowser(f, phaseAccount(t, f, "policy-admin", "admin"))
	account := phaseAccount(t, f, "policy-owner", "user")
	owner := phaseBrowser(f, account)

	initiallyEnabled := sessionFeatures(t, f).PersonalLines
	admin.get("/admin/settings", http.StatusForbidden)
	unauthorized := url.Values{
		"action": {"personal-lines"}, "csrf": {hidden(t, admin.get(personalLinesPagePath, http.StatusOK).body, "csrf")},
	}
	if !initiallyEnabled {
		unauthorized.Set("personalLines", "on")
	}
	admin.post("/admin/settings", unauthorized, http.StatusForbidden)
	unauthorized.Del("csrf")
	operator.post("/admin/settings", unauthorized, http.StatusForbidden)
	if sessionFeatures(t, f).PersonalLines != initiallyEnabled {
		t.Fatal("unauthorized form changed the personal-line feature")
	}
	unauthorized.Set("personalLineAllowlist", "https://inside.example.test")
	phaseRequest(operator, "/admin/settings", unauthorized, http.StatusBadRequest)
	if sessionFeatures(t, f).PersonalLines != initiallyEnabled {
		t.Fatal("invalid allowlist partly changed settings")
	}
	enableWebPersonalLines(operator, " 192.168.6.21\r\n\n10.12.13.14/24 ")
	settings, err := config.Read(t.Context(), f.db)
	if err != nil || !settings.PersonalLines || !sessionFeatures(t, f).PersonalLines ||
		len(settings.PersonalLineAllowlist) != 2 || !slices.Contains(settings.PersonalLineAllowlist, "10.12.13.0/24") ||
		!slices.Contains(settings.PersonalLineAllowlist, "192.168.6.21/32") {
		t.Fatal("global policy or canonical address allowlist did not persist")
	}
	if body := operator.get("/admin/settings", http.StatusOK).body; !strings.Contains(body, "10.12.13.0/24") ||
		!strings.Contains(body, "192.168.6.21/32") {
		t.Fatal("administrator cannot review canonical allowlist")
	}
	phaseRequest(owner, personalLinesPagePath, url.Values{
		"action": {"save"}, "kind": {"tailscale"}, "enrollment": {"interactive"}, "name": {"保留线路"},
	}, http.StatusSeeOther)

	eventCount := func() int {
		t.Helper()
		var count int
		if err := f.db.QueryRow("SELECT COUNT(*) FROM events WHERE account_id=? AND type=?", account.ID, wire.EventLinesChanged).Scan(&count); err != nil {
			t.Fatal(err)
		}
		return count
	}
	before := eventCount()
	path := "/admin/accounts/" + url.PathEscape(account.ID)
	phaseRequest(admin, path, url.Values{
		"action": {"details"}, "role": {"user"}, "maxDevices": {"10"}, "platformNetwork": {"on"},
		"idConnectIn": {"on"}, "idConnectOut": {"on"},
	}, http.StatusSeeOther)
	if eventCount() != before+1 {
		t.Fatal("personal-line permission change did not publish the account event")
	}
	body := owner.get(personalLinesPagePath, http.StatusOK).body
	if !strings.Contains(body, "保留线路") || !strings.Contains(body, "受账号或服务策略限制") ||
		strings.Contains(body, "新增个人 Headscale") {
		t.Fatal("permission shutdown concealed existing lines or left creation visible")
	}
	owner.get(personalLinesPagePath+"?kind=headscale", http.StatusForbidden)
	phaseRequest(owner, personalLinesPagePath, url.Values{
		"action": {"save"}, "kind": {"headscale"}, "enrollment": {"interactive"}, "name": {"越权线路"},
		"controlURL": {"https://another-line.example.test"},
	}, http.StatusForbidden)
}
