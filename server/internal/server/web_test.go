package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/mail"
	"quietdesk/server/internal/testheadscale"
)

type browserFixture struct {
	f       *fixture
	cookies map[string]*http.Cookie
	agent   string
	origin  string
}
type webResponse struct {
	status int
	body   string
	header http.Header
}

func newBrowser(f *fixture) *browserFixture {
	return &browserFixture{f: f, cookies: map[string]*http.Cookie{}}
}

func (b *browserFixture) send(method, path string, values url.Values, status int) webResponse {
	t := b.f.t
	t.Helper()
	r, err := http.NewRequestWithContext(t.Context(), method, b.f.test.URL+path, strings.NewReader(values.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	if b.origin != "" {
		r.Header.Set("Origin", b.origin)
	}
	if b.agent != "" {
		r.Header.Set("User-Agent", b.agent)
	}
	if method == http.MethodPost {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for _, cookie := range b.cookies {
		r.AddCookie(&http.Cookie{Name: cookie.Name, Value: cookie.Value})
	}
	client := *b.f.test.Client()
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	for _, cookie := range response.Cookies() {
		if cookie.MaxAge < 0 {
			delete(b.cookies, cookie.Name)
		} else {
			b.cookies[cookie.Name] = cookie
		}
	}
	data, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	view := webResponse{response.StatusCode, string(data), response.Header}
	if view.status != status {
		t.Fatalf("%s status = %d, expected %d, body contains render error: %v", r.URL.Path, view.status, status, strings.Contains(view.body, "暂时无法加载页面"))
	}
	return view
}

func (b *browserFixture) get(path string, status int) webResponse {
	b.f.t.Helper()
	return b.send(http.MethodGet, path, nil, status)
}
func (b *browserFixture) post(path string, values url.Values, status int) webResponse {
	b.f.t.Helper()
	return b.send(http.MethodPost, path, values, status)
}

func hidden(t *testing.T, body, name string) string {
	t.Helper()
	m := regexp.MustCompile(`name="` + regexp.QuoteMeta(name) + `" value="([^"]+)"`).FindStringSubmatch(body)
	if len(m) != 2 {
		t.Fatalf("missing form field %s", name)
	}
	return m[1]
}

func (b *browserFixture) login(username, password, factor string) {
	b.f.t.Helper()
	csrf := hidden(b.f.t, b.get("/login", http.StatusOK).body, "csrf")
	b.post("/login", url.Values{"csrf": {csrf}, "username": {username}, "password": {password}, "totp": {factor}}, http.StatusSeeOther)
}

func TestWebSetupRoleFencesAndSecurityHeaders(t *testing.T) {
	f := newFixture(t, false)
	b := newBrowser(f)
	if b.get("/me", http.StatusSeeOther).header.Get("Location") != "/login" {
		t.Fatal("protected page did not lead to login")
	}
	view := b.get("/setup", http.StatusOK)
	csrf := hidden(t, view.body, "csrf")
	for _, name := range []string{"Content-Security-Policy", "X-Frame-Options", "Referrer-Policy", "Cache-Control"} {
		if view.header.Get(name) == "" {
			t.Fatalf("missing web header %s", name)
		}
	}
	b.post("/setup", url.Values{"username": {"ignored"}}, http.StatusForbidden)
	b.post("/setup", url.Values{"csrf": {"invalid"}, "username": {"ignored"}}, http.StatusForbidden)
	hs := testheadscale.New()
	defer hs.Close()
	b.post("/setup", url.Values{"csrf": {csrf}, "username": {"web-root"}, "password": {syntheticPass}, "origin": {"https://desk.example.test"}, "controlURL": {hs.URL}, "apiKey": {testheadscale.APIKey}}, http.StatusSeeOther)
	b.get("/setup", http.StatusNotFound)
	cookie := b.cookies["__Host-qd-session"]
	if cookie == nil || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" {
		t.Fatal("unexpected session cookie attributes")
	}
	if body := b.get("/admin/networks", http.StatusOK).body; !strings.Contains(body, hs.URL) || strings.Contains(body, testheadscale.APIKey) {
		t.Fatal("Headscale setup was not displayed safely")
	}
	var persisted string
	if err := f.db.QueryRow(`SELECT value_json FROM settings WHERE key='server'`).Scan(&persisted); err != nil || !strings.Contains(persisted, "https://desk.example.test") {
		t.Fatal("setup origin was not persisted")
	}
	for _, path := range []string{"/me", "/me/devices", "/me/enroll", "/me/security", "/admin", "/admin/accounts", "/admin/devices", "/admin/settings", "/admin/invites", "/admin/audit", "/static/console.js"} {
		b.get(path, http.StatusOK)
	}
	accountToken := hidden(t, b.get("/admin/accounts", http.StatusOK).body, "csrf")
	b.post("/admin/accounts", url.Values{"csrf": {accountToken}, "username": {"web-user"}, "password": {syntheticPass}, "role": {"user"}}, http.StatusSeeOther)
	admin, err := f.service.Accounts.CreateAccount(t.Context(), accounts.NewAccount{Username: "web-admin", Password: syntheticPass}, "admin", "")
	if err != nil {
		t.Fatal(err)
	}
	userBrowser := newBrowser(f)
	userBrowser.login("web-user", syntheticPass, "")
	userBrowser.get("/admin", http.StatusForbidden)
	adminBrowser := newBrowser(f)
	adminBrowser.login(admin.Username, syntheticPass, "")
	day := f.clock().UTC().Format(time.DateOnly)
	for _, operator := range []struct {
		browser *browserFixture
		super   bool
	}{{b, true}, {adminBrowser, false}} {
		body := operator.browser.get("/admin", http.StatusOK).body
		for _, path := range []string{"/admin/networks", "/admin/settings", "/admin/upgrade"} {
			if strings.Contains(body, `href="`+path+`"`) != operator.super {
				t.Fatalf("incorrect dashboard access to %s for superadmin=%t", path, operator.super)
			}
		}
		for _, link := range []string{"/admin/devices?online=yes", "/admin/audit?q=auth.login", "/admin/sessions?from=" + day + "&amp;to=" + day} {
			if !strings.Contains(body, `href="`+link+`"`) {
				t.Errorf("missing dashboard link to %s", link)
			}
		}
	}
	adminBrowser.get("/admin/networks", http.StatusForbidden)
	adminBrowser.get("/admin/settings", http.StatusForbidden)
	var superID string
	if err := f.db.QueryRow(`SELECT id FROM accounts WHERE role='superadmin'`).Scan(&superID); err != nil {
		t.Fatal(err)
	}
	adminBrowser.get("/admin/accounts/"+superID, http.StatusForbidden)
	adminCSRF := hidden(t, adminBrowser.get("/admin/accounts", http.StatusOK).body, "csrf")
	adminBrowser.post("/admin/accounts", url.Values{"csrf": {adminCSRF}, "username": {"admin-shadow"}, "password": {syntheticPass}, "role": {"admin"}}, http.StatusForbidden)
}

func obtainProof(t *testing.T, f *fixture, purpose wire.POWPurpose) wire.POWSolution {
	t.Helper()
	request, err := http.NewRequestWithContext(t.Context(), http.MethodPost, f.test.URL+"/api/v1/pow/challenge", strings.NewReader(`{"purpose":"`+string(purpose)+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := f.test.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	challenge := decodeResponse[wire.POWChallenge](t, response, http.StatusOK)
	solution, err := challenge.Solve(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return solution
}

func TestWebRegistrationInvitationVerificationAndPrivateRecovery(t *testing.T) {
	f := newFixture(t, true)
	b := newBrowser(f)
	b.get("/register", http.StatusForbidden)
	f.update(func(s *config.Settings) { s.Registration = wire.RegistrationInvite })
	view := b.get("/register", http.StatusOK)
	if !strings.Contains(view.body, `name="invite"`) {
		t.Fatal("invitation field missing")
	}
	csrf := hidden(t, view.body, "csrf")
	proof := obtainProof(t, f, wire.POWRegister)
	fields := url.Values{"csrf": {csrf}, "username": {"new-web-user"}, "password": {syntheticPass}, "email": {"registered@example.test"}, "pow-id": {proof.ID}, "pow-nonce": {proof.Nonce}}
	b.post("/register", fields, http.StatusGone)
	creator := f.create("invite-admin-web")
	invite, err := f.service.Accounts.CreateInvite(t.Context(), creator.ID, 1, f.clock().Add(time.Hour), "fixture invitation")
	if err != nil {
		t.Fatal(err)
	}
	inviteProof := obtainProof(t, f, wire.POWRegister)
	b.post("/register", url.Values{"csrf": {csrf}, "username": {"invited-web-user"}, "password": {syntheticPass}, "email": {"invited@example.test"}, "invite": {invite}, "pow-id": {inviteProof.ID}, "pow-nonce": {inviteProof.Nonce}}, http.StatusOK)

	f.update(func(s *config.Settings) { s.Registration = wire.RegistrationOpen })
	if strings.Contains(b.get("/register", http.StatusOK).body, `name="invite"`) {
		t.Fatal("open registration asks for an invite")
	}
	proof = obtainProof(t, f, wire.POWRegister)
	fields.Set("pow-id", proof.ID)
	fields.Set("pow-nonce", proof.Nonce)
	verify := b.post("/register", fields, http.StatusOK)
	if !strings.Contains(verify.body, "请查收验证邮件") {
		t.Fatal("registration did not proceed to verification")
	}
	b.post("/login", url.Values{"csrf": {csrf}, "username": {"new-web-user"}, "password": {syntheticPass}}, http.StatusForbidden)
	code := f.mail.wait(t, "registered@example.test", mail.Verify)
	b.post("/verify", url.Values{"csrf": {csrf}, "email": {"registered@example.test"}, "code": {code}}, http.StatusSeeOther)
	b.login("new-web-user", syntheticPass, "")
	for _, email := range []string{"registered@example.test", "unknown@example.test"} {
		proof = obtainProof(t, f, wire.POWForgot)
		view := b.post("/forgot", url.Values{"csrf": {csrf}, "email": {email}, "pow-id": {proof.ID}, "pow-nonce": {proof.Nonce}}, http.StatusOK)
		if !strings.Contains(view.body, "如果邮箱已关联账号并通过验证") {
			t.Fatal("password recovery response disclosed account eligibility")
		}
	}
	f.assertLogSafe(syntheticPass, code)
}

func TestOpenRegistrationRejectsUnverifiedAndLimitsSameIP(t *testing.T) {
	f := newFixture(t, true)
	f.update(func(s *config.Settings) { s.Registration = wire.RegistrationOpen })
	browser := newBrowser(f)
	csrf := hidden(t, browser.get("/register", http.StatusOK).body, "csrf")
	for attempt := 0; attempt <= 5; attempt++ {
		proof := obtainProof(t, f, wire.POWRegister)
		username := "open-account-" + strconv.Itoa(attempt)
		expected := http.StatusOK
		if attempt == 5 {
			expected = http.StatusTooManyRequests
		}
		result := browser.post("/register", url.Values{"csrf": {csrf}, "username": {username},
			"password": {syntheticPass}, "email": {username + "@example.test"},
			"pow-id": {proof.ID}, "pow-nonce": {proof.Nonce}}, expected)
		if attempt < 5 && !strings.Contains(result.body, "请查收验证邮件") {
			t.Fatal("open registration did not create a pending account")
		}
	}
	browser.post("/login", url.Values{"csrf": {csrf}, "username": {"open-account-0"}, "password": {syntheticPass}},
		http.StatusForbidden)
	var count int
	if err := f.db.QueryRow(`SELECT count(*) FROM accounts WHERE username LIKE 'open-account-%' AND status='pending'`).Scan(&count); err != nil || count != 5 {
		t.Fatal("the blocked registration affected the pending account count")
	}
}

func TestWebTOTPRecoveryAndPasswordChangeRevokesDevices(t *testing.T) {
	f := newFixture(t, false)
	f.create("security-web")
	client := f.device()
	f.logIn(client, "security-web")
	b := newBrowser(f)
	b.login("security-web", syntheticPass, "")
	csrf := hidden(t, b.get("/me/security", http.StatusOK).body, "csrf")
	view := b.post("/me/security", url.Values{"csrf": {csrf}, "action": {"enable-start"}}, http.StatusOK)
	secretText := hidden(t, view.body, "secret")
	secret, err := auth.DecodeTOTPSecret(secretText)
	if err != nil {
		t.Fatal(err)
	}
	view = b.post("/me/security", url.Values{"csrf": {csrf}, "action": {"enable-confirm"}, "secret": {secretText}, "code": {auth.TOTPAt(secret, f.clock())}}, http.StatusOK)
	if !strings.Contains(view.body, "两步验证已开启") {
		t.Fatal("TOTP was not enabled")
	}
	codes := regexp.MustCompile(`<li>([A-Z0-9]{10})</li>`).FindAllStringSubmatch(view.body, -1)
	if len(codes) != 10 {
		t.Fatal("wrong number of recovery codes")
	}
	other := newBrowser(f)
	factorCSRF := hidden(t, other.get("/login", http.StatusOK).body, "csrf")
	other.post("/login", url.Values{"csrf": {factorCSRF}, "username": {"security-web"}, "password": {syntheticPass}}, http.StatusUnauthorized)
	f.now.Add(30)
	other.login("security-web", syntheticPass, auth.TOTPAt(secret, f.clock()))
	newBrowser(f).login("security-web", syntheticPass, codes[0][1])
	fresh := newBrowser(f)
	csrfFresh := hidden(t, fresh.get("/login", http.StatusOK).body, "csrf")
	fresh.post("/login", url.Values{"csrf": {csrfFresh}, "username": {"security-web"}, "password": {syntheticPass}, "totp": {codes[0][1]}}, http.StatusUnauthorized)
	b.post("/me/security", url.Values{"csrf": {csrf}, "action": {"password"}, "current": {syntheticPass}, "password": {changedPass}}, http.StatusSeeOther)
	other.get("/me", http.StatusSeeOther)
	fail(t, client, http.MethodGet, "/devices", nil, wire.CodeDeviceRevoked)
	f.assertLogSafe(syntheticPass, changedPass, secretText, codes[0][1])
}

func TestWebOneTimeLinkAndEnrollmentQR(t *testing.T) {
	f := newFixture(t, false)
	f.create("link-web")
	client := f.device()
	f.logIn(client, "link-web")
	issue := func() string {
		link := signed[wire.WebLinkResponse](t, client, http.MethodPost, "/web/link", wire.EmptyRequest{}, http.StatusOK)
		value, err := url.Parse(link.URL)
		if err != nil {
			t.Fatal(err)
		}
		return value.Path
	}
	path := issue()
	b := newBrowser(f)
	view := b.get(path, http.StatusOK)
	csrf := hidden(t, view.body, "csrf")
	if b.cookies["__Host-qd-session"] != nil {
		t.Fatal("GET consumed the link")
	}
	b.post(path, url.Values{"csrf": {csrf}}, http.StatusSeeOther)
	b.get(path, http.StatusGone)
	path = issue()
	f.now.Add(int64(time.Minute.Seconds() + 1))
	b.get(path, http.StatusGone)
	view = b.get("/me/enroll", http.StatusOK)
	csrf = hidden(t, view.body, "csrf")
	view = b.post("/me/enroll", url.Values{"csrf": {csrf}, "action": {"link"}}, http.StatusOK)
	if !strings.Contains(view.body, "quietdesk://enroll?") || !strings.Contains(view.body, "data:image/png;base64,") {
		t.Fatal("login link or QR missing")
	}
	f.assertLogSafe(path)
}

func TestWebMailConfigurationEncryptsPasswordAndEnablesPublicRegistration(t *testing.T) {
	f := newFixture(t, false)
	f.create("settings-web")
	b := newBrowser(f)
	b.login("settings-web", syntheticPass, "")
	csrf := hidden(t, b.get("/admin/settings", http.StatusOK).body, "csrf")
	b.get("/register", http.StatusForbidden)
	mailConfigured := func(browser *browserFixture) (*bool, string) {
		t.Helper()
		body := browser.get(wire.APIPrefix+"/server/info", http.StatusOK).body
		var info wire.ServerInfo
		if err := json.Unmarshal([]byte(body), &info); err != nil {
			t.Fatal(err)
		}
		return info.Features.MailConfigured, body
	}
	if configured, _ := mailConfigured(b); configured == nil || *configured {
		t.Fatal("unconfigured mail status missing")
	}
	const smtpPassword = "smtp synthetic secret"
	view := b.post("/admin/settings", url.Values{"csrf": {csrf}, "action": {"smtp"}, "host": {"127.0.0.1"}, "port": {"587"}, "from": {"sender@example.test"}, "username": {"test"}, "password": {smtpPassword}}, http.StatusOK)
	if !strings.Contains(view.body, "设置已保存") || strings.Contains(view.body, smtpPassword) {
		t.Fatal("SMTP configuration result was incorrect")
	}
	var encoded string
	if err := f.db.QueryRow(`SELECT value_json FROM settings WHERE key='smtp'`).Scan(&encoded); err != nil || strings.Contains(encoded, smtpPassword) || !strings.Contains(encoded, `"password":`) {
		t.Fatal("SMTP credential was not saved as ciphertext")
	}
	if configured, body := mailConfigured(b); configured == nil || !*configured ||
		strings.Contains(body, "sender@example.test") || strings.Contains(body, smtpPassword) {
		t.Fatal("public mail availability missing or included private configuration")
	}
	fields := url.Values{"csrf": {csrf}, "action": {"policy"}, "registration": {"open"}, "origin": {"https://desk.example.test"}, "certDays": {"7"}, "presence": {"30"}, "auditDays": {"90"}, "powBits": {"8"}}
	for id, values := range map[string][2]string{"loginIP": {"10", "60"}, "loginFailures": {"5", "900"}, "registerIP": {"5", "3600"}, "mail": {"5", "3600"}, "deviceCode": {"20", "3600"}, "deviceAPI": {"600", "60"}, "enrollment": {"12", "3600"}} {
		fields.Set(id+"-count", values[0])
		fields.Set(id+"-seconds", values[1])
	}
	b.post("/admin/settings", fields, http.StatusOK)
	b.get("/register", http.StatusOK)
	f.assertLogSafe(smtpPassword)
	if _, err := f.db.ExecContext(t.Context(), `UPDATE settings SET value_json = '{"password":"AA=="}' WHERE key='smtp'`); err != nil {
		t.Fatal(err)
	}
	if configured, _ := mailConfigured(b); configured != nil {
		t.Fatal("unreadable mail configuration should omit availability")
	}
	if configured, _ := mailConfigured(newBrowser(newFixture(t, true))); configured == nil || !*configured {
		t.Fatal("fallback mail availability missing")
	}
}
