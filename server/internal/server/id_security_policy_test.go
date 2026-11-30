package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/config"
)

func TestIDSecurityPolicyWebRolesAndActiveDeviceNotification(t *testing.T) {
	f := newFixture(t, false)
	root := phaseAccount(t, f, "security-policy-root", "superadmin")
	admin := phaseAccount(t, f, "security-policy-admin", "admin")
	other := phaseAccount(t, f, "security-policy-host", "user")
	first, second := f.device(), f.device()
	f.logIn(first, other.Username)
	f.logIn(second, other.Username)
	before := signed[wire.ServerInfo](t, first, http.MethodGet, "/server/info", nil, http.StatusOK)
	if before.Policy.IDConnect != nil {
		t.Fatal("unconfigured server must preserve the old optional policy shape")
	}
	browser := phaseBrowser(f, root)
	page := browser.get("/admin/settings", http.StatusOK)
	if !strings.Contains(page.body, "ID 连接最低安全策略") {
		t.Fatal("operator cannot find the host security policy")
	}
	allowed := url.Values{"csrf": {hidden(t, page.body, "csrf")}, "action": {"id-security-policy"},
		"idMinCodeStyle": {"alnum8"}, "idAllowFixedPassword": {"on"}, "idMinFixedPassword": {"14"}}
	denied := phaseBrowser(f, admin)
	deniedCSRF := hidden(t, denied.get("/admin", http.StatusOK).body, "csrf")
	denied.post("/admin/settings", url.Values{"csrf": {deniedCSRF}, "action": {"id-security-policy"}}, http.StatusForbidden)
	browser.post("/admin/settings", url.Values{"action": {"id-security-policy"}}, http.StatusForbidden)
	browser.post("/admin/settings", allowed, http.StatusOK)
	want := wire.IDSecurityPolicy{MinCodeStyle: "alnum8", AllowFixedPassword: true, MinFixedPassword: 14}
	after := signed[wire.ServerInfo](t, second, http.MethodGet, "/server/info", nil, http.StatusOK)
	if after.Policy.IDConnect == nil || *after.Policy.IDConnect != want {
		t.Fatal("signed clients did not receive the committed policy")
	}
	browser.post("/admin/settings", allowed, http.StatusOK) // An unchanged policy requires no new event.
	var eventCount int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM events WHERE account_id=? AND device_uuid IS NULL AND type=?`,
		other.ID, wire.EventPolicyChanged).Scan(&eventCount); err != nil || eventCount != 1 {
		t.Fatal("active devices without presence did not receive exactly one account policy transition")
	}
	allowed.Set("idMinCodeStyle", "unrecognized")
	browser.post("/admin/settings", allowed, http.StatusOK)
	settings, err := config.Read(t.Context(), f.db)
	if err != nil || settings.Policy.IDConnect == nil || *settings.Policy.IDConnect != want {
		t.Fatal("invalid policy overwrote established minimum")
	}
}
