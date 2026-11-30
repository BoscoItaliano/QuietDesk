package server

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/mail"
)

func TestForcedTwoFactorPolicyRestrictsWebAndNewDeviceLogin(t *testing.T) {
	f := newFixture(t, false)
	root := f.create("factor-root")
	users := []struct{ role, name string }{{"user", "factor-user"}, {"admin", "factor-admin"}, {"superadmin", root.Username}}
	for _, details := range users[:2] {
		if _, err := f.service.Accounts.CreateAccount(t.Context(), accounts.NewAccount{Username: details.name, Password: syntheticPass}, details.role, ""); err != nil {
			t.Fatal(err)
		}
	}
	rootBrowser := newBrowser(f)
	rootBrowser.login(root.Username, syntheticPass, "")
	csrf := hidden(t, rootBrowser.get("/admin/settings", http.StatusOK).body, "csrf")
	rootBrowser.post("/admin/settings", url.Values{"csrf": {csrf}, "action": {"two-factor-policy"}, "twoFactorPolicy": {"admins"}}, http.StatusOK)
	persisted, err := config.Read(t.Context(), f.db)
	if err != nil || persisted.TwoFactorPolicy != config.TwoFactorAdmins {
		t.Fatal("superadmin could not save force policy")
	}
	if location := rootBrowser.get("/admin", http.StatusSeeOther).header.Get("Location"); location != "/me/security" {
		t.Fatal("an existing web session escaped the new force policy")
	}
	for _, policy := range []string{config.TwoFactorOff, config.TwoFactorAdmins, config.TwoFactorAll} {
		f.update(func(settings *config.Settings) { settings.TwoFactorPolicy = policy })
		for _, details := range users {
			browser := newBrowser(f)
			browser.login(details.name, syntheticPass, "")
			device := f.device()
			shouldRestrict := policy == config.TwoFactorAll || policy == config.TwoFactorAdmins && details.role != "user"
			if !shouldRestrict {
				browser.get("/me", http.StatusOK)
				f.logIn(device, details.name)
				continue
			}
			view := browser.get("/me/security", http.StatusOK).body
			if !strings.Contains(view, "服务要求此账号先开启两步验证") ||
				strings.Contains(view, "网页会话") || strings.Contains(view, "修改密码") {
				t.Fatal("restricted session rendered account controls before two-factor setup")
			}
			for _, path := range []string{"/me", "/me/devices", "/me/enroll", "/admin/settings"} {
				if location := browser.get(path, http.StatusSeeOther).header.Get("Location"); location != "/me/security" {
					t.Fatal("restricted session did not redirect to two-factor setup")
				}
			}
			browser.post("/me/security", url.Values{"csrf": {hidden(t, view, "csrf")}, "action": {"security-preferences"}}, http.StatusForbidden)
			fail(t, device, http.MethodPost, "/auth/login",
				wire.LoginRequest{Username: details.name, Password: syntheticPass, Device: device.Device}, wire.CodeTOTPSetupRequired)
		}
	}
	browser := newBrowser(f)
	browser.login("factor-admin", syntheticPass, "")
	csrf = hidden(t, browser.get("/me/security", http.StatusOK).body, "csrf")
	view := browser.post("/me/security", url.Values{"csrf": {csrf}, "action": {"enable-start"}}, http.StatusOK)
	raw := hidden(t, view.body, "secret")
	secret, err := auth.DecodeTOTPSecret(raw)
	if err != nil {
		t.Fatal(err)
	}
	enabled := browser.post("/me/security", url.Values{"csrf": {csrf}, "action": {"enable-confirm"},
		"secret": {raw}, "code": {auth.TOTPAt(secret, f.clock())}}, http.StatusOK)
	if !strings.Contains(enabled.body, "两步验证已开启") || strings.Contains(enabled.body, "关闭两步验证</button>") {
		t.Fatal("required TOTP cannot be disabled after successful setup")
	}
	browser.get("/me", http.StatusOK)
	browser.post("/me/security", url.Values{"csrf": {csrf}, "action": {"disable"}}, http.StatusForbidden)
	f.now.Add(30)
	device := f.device()
	signed[wire.LoginResponse](t, device, http.MethodPost, "/auth/login", wire.LoginRequest{Username: "factor-admin",
		Password: syntheticPass, TOTP: auth.TOTPAt(secret, f.clock()), Device: device.Device}, http.StatusOK)
	var auditCount int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action='admin.settings.two-factor-policy'`).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatal("forced policy change was not recorded")
	}
	f.assertLogSafe(raw, syntheticPass)
}

func TestRequiredTwoFactorActivationRevokesOtherPasswordOnlyCookies(t *testing.T) {
	f := newFixture(t, false)
	user := f.create("factor-browser-isolation")
	beforePolicy, concurrent, enrolling := newBrowser(f), newBrowser(f), newBrowser(f)
	beforePolicy.login(user.Username, syntheticPass, "")
	f.update(func(settings *config.Settings) { settings.TwoFactorPolicy = config.TwoFactorAll })
	concurrent.login(user.Username, syntheticPass, "")
	enrolling.login(user.Username, syntheticPass, "")
	if location := concurrent.get("/me", http.StatusSeeOther).header.Get("Location"); location != "/me/security" {
		t.Fatal("second browser did not receive a restricted session")
	}
	csrf := hidden(t, enrolling.get("/me/security", http.StatusOK).body, "csrf")
	form := enrolling.post("/me/security", url.Values{"csrf": {csrf}, "action": {"enable-start"}}, http.StatusOK)
	raw := hidden(t, form.body, "secret")
	key, err := auth.DecodeTOTPSecret(raw)
	if err != nil {
		t.Fatal(err)
	}
	enrolling.post("/me/security", url.Values{"csrf": {csrf}, "action": {"enable-confirm"},
		"secret": {raw}, "code": {auth.TOTPAt(key, f.clock())}}, http.StatusOK)
	enrolling.get("/me", http.StatusOK)
	for _, previous := range []*browserFixture{beforePolicy, concurrent} {
		if location := previous.get("/me", http.StatusSeeOther).header.Get("Location"); location != "/login" {
			t.Fatal("a browser that did not prove the factor retained access")
		}
	}
	var revoked int
	if err := f.db.QueryRow(`SELECT json_extract(detail_json,'$.revokedWebSessions')
		FROM audit WHERE action='account.totp.enable' AND actor_id=?`, user.ID).Scan(&revoked); err != nil || revoked != 2 {
		t.Fatal("revoked password-only sessions were not audited")
	}
}

func TestNewDeviceMailRequiresVerificationConfigurationAndPreference(t *testing.T) {
	const email = "new-device-fixture@example.test"
	for _, configured := range []bool{false, true} {
		name := "unconfigured"
		if configured {
			name = "configured"
		}
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, configured)
			user := f.create("mail-fixture")
			if _, err := f.db.Exec(`UPDATE accounts SET email=? WHERE id=?`, email, user.ID); err != nil {
				t.Fatal(err)
			}
			f.logIn(f.device(), user.Username)
			if configured && f.mail.last(email, mail.NewDevice) != "" {
				t.Fatal("unverified email received a device message")
			}
			if _, err := f.db.Exec(`UPDATE accounts SET email_verified=1 WHERE id=?`, user.ID); err != nil {
				t.Fatal(err)
			}
			device := f.device()
			device.Device.Name = "Verification Device"
			f.logIn(device, user.Username)
			if !configured {
				if strings.Contains(f.logs.output(), "new-device") {
					t.Fatal("unconfigured mail transport was invoked")
				}
				return
			}
			message := f.mail.last(email, mail.NewDevice)
			for _, want := range []string{device.Device.Name, device.Device.Platform, f.clock().UTC().Format("2006-01-02 15:04:05 UTC"), "127.0.0.1"} {
				if !strings.Contains(message, want) {
					t.Fatal("new-device email omitted enrollment metadata")
				}
			}
			f.now.Add(1)
			f.logIn(device, user.Username)
			assertNoMoreMail := func() {
				t.Helper()
				if f.mail.last(email, mail.NewDevice) != message {
					t.Fatal("an existing login or mail opt-out sent a duplicate message")
				}
			}
			assertNoMoreMail()
			browser := newBrowser(f)
			browser.login(user.Username, syntheticPass, "")
			csrf := hidden(t, browser.get("/me/security", http.StatusOK).body, "csrf")
			browser.post("/me/security", url.Values{"csrf": {csrf}, "action": {"security-preferences"}}, http.StatusOK)
			f.logIn(f.device(), user.Username)
			assertNoMoreMail()
		})
	}
}

func browserSessionID(t *testing.T, browser *browserFixture, agent string) string {
	t.Helper()
	page := browser.get("/me/security", http.StatusOK).body
	match := regexp.MustCompile(`(?s)<td>` + regexp.QuoteMeta(agent) + `(?:<small>当前会话</small>)?</td>.*?name="webSession" value="([^"]+)"`).FindStringSubmatch(page)
	if len(match) != 2 || !strings.Contains(page, "127.0.0.1") || !strings.Contains(page, "创建时间") || !strings.Contains(page, "最近活动") {
		t.Fatal("web session metadata not rendered")
	}
	for _, cookie := range browser.cookies {
		if cookie.Name == "__Host-qd-session" && strings.Contains(page, cookie.Value) {
			t.Fatal("web session credential leaked into HTML")
		}
	}
	return match[1]
}

func TestWebSessionListingScopedRevocationAndAudit(t *testing.T) {
	f := newFixture(t, false)
	user, other := f.create("session-owner"), f.create("session-outsider")
	first, second, outsider := newBrowser(f), newBrowser(f), newBrowser(f)
	first.agent, second.agent, outsider.agent = "Fixture Browser A", "Fixture Browser B", "Fixture Browser Outside"
	first.login(user.Username, syntheticPass, "")
	second.login(user.Username, syntheticPass, "")
	outsider.login(other.Username, syntheticPass, "")
	target := browserSessionID(t, first, second.agent)
	foreign := browserSessionID(t, outsider, outsider.agent)
	view := first.get("/me/security", http.StatusOK)
	if strings.Contains(view.body, outsider.agent) {
		t.Fatal("another account's web session was visible")
	}
	csrf := hidden(t, view.body, "csrf")
	first.post("/me/security", url.Values{"csrf": {csrf}, "action": {"revoke-web"}, "webSession": {foreign}}, http.StatusNotFound)
	first.post("/me/security", url.Values{"csrf": {csrf}, "action": {"revoke-web"}, "webSession": {target}}, http.StatusOK)
	second.get("/me", http.StatusSeeOther)
	first.get("/me", http.StatusOK)
	second.login(user.Username, syntheticPass, "")
	ended := first.post("/me/security", url.Values{"csrf": {csrf}, "action": {"revoke-all-web"}}, http.StatusSeeOther)
	if ended.header.Get("Location") != "/login" || first.cookies["__Host-qd-session"] != nil {
		t.Fatal("signing out all web sessions did not clear current browser")
	}
	second.get("/me", http.StatusSeeOther)
	outsider.get("/me", http.StatusOK)
	var count int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action='web.sessions.revoke' AND actor_id=?`, user.ID).Scan(&count); err != nil || count != 2 {
		t.Fatal("only successful web-session revocations should be audited")
	}
}
