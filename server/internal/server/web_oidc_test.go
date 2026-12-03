package server

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	jose "github.com/go-jose/go-jose/v4"

	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/oidclogin"
)

type oidcTestIDP struct {
	server  *httptest.Server
	path    string
	now     func() time.Time
	mu      sync.Mutex
	key     ed25519.PrivateKey
	kid     string
	params  map[string]url.Values
	fault   string
	offline bool
}

const testClientSecret = "synthetic TLS OIDC fixture secret"
const testClientID = "quietdesk-fixture"

func testOIDCProvider(t *testing.T) *oidcTestIDP {
	p := &oidcTestIDP{params: make(map[string]url.Values)}
	p.rotate(t, "first")
	p.server = httptest.NewTLSServer(http.HandlerFunc(p.serve))
	t.Cleanup(p.server.Close)
	return p
}

func (p *oidcTestIDP) rotate(t *testing.T, kid string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	p.kid, p.key = kid, key
}

func (p *oidcTestIDP) serve(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.offline {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	var issuerPath string
	switch {
	case strings.HasPrefix(r.URL.Path, "/first/"):
		issuerPath = "/first"
	case strings.HasPrefix(r.URL.Path, "/second/"):
		issuerPath = "/second"
	default:
		http.NotFound(w, r)
		return
	}
	issuer := p.server.URL + issuerPath
	send := func(data any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(data)
	}
	switch strings.TrimPrefix(r.URL.Path, issuerPath) {
	case "/.well-known/openid-configuration":
		send(map[string]any{"issuer": issuer, "authorization_endpoint": issuer + "/authorize", "token_endpoint": issuer + "/token",
			"jwks_uri": issuer + "/jwks", "id_token_signing_alg_values_supported": []string{"EdDSA"}})
	case "/authorize":
		q := r.URL.Query()
		redirect := q.Get("redirect_uri")
		validRedirect := issuerPath == "/first" && (redirect == p.path+"/first" || redirect == p.path+"/other-org") ||
			issuerPath == "/second" && redirect == p.path+"/second"
		if !validRedirect || q.Get("client_id") != testClientID || q.Get("scope") != "openid" ||
			q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" ||
			q.Get("state") == "" || q.Get("code_challenge") == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		code, err := auth.RandomToken()
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		p.params[code] = q
		http.Redirect(w, r, redirect+"?"+url.Values{"state": {q.Get("state")}, "code": {code}, "iss": {issuer}}.Encode(), http.StatusSeeOther)
	case "/token":
		if r.ParseForm() != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		clientID, secret, ok := r.BasicAuth()
		secret, _ = url.QueryUnescape(secret)
		code := r.PostForm.Get("code")
		q, exists := p.params[code]
		proof := sha256.Sum256([]byte(r.PostForm.Get("code_verifier")))
		if !ok || clientID != testClientID || secret != testClientSecret || !exists ||
			r.PostForm.Get("grant_type") != "authorization_code" || r.PostForm.Get("redirect_uri") != q.Get("redirect_uri") ||
			base64.RawURLEncoding.EncodeToString(proof[:]) != q.Get("code_challenge") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		delete(p.params, code)
		now := p.now()
		claims := map[string]any{"sub": "synthetic-stable-subject", "iss": issuer, "aud": testClientID, "azp": testClientID,
			"iat": now.Unix(), "exp": now.Add(time.Minute).Unix(), "nonce": q.Get("nonce"),
			"email": "same@example.test", "email_verified": true, "amr": []string{"mfa"},
			"acr": "fixture-mfa", "auth_time": now.Unix()}
		key := p.key
		switch p.fault {
		case "nonce":
			claims["nonce"] = "wrong"
		case "audience":
			claims["aud"] = "another-client"
		case "azp":
			claims["azp"] = "another-client"
		case "issuer":
			claims["iss"] = p.server.URL + "/second"
		case "expired":
			claims["exp"] = now.Add(-time.Second).Unix()
		case "future":
			claims["iat"] = now.Add(time.Hour).Unix()
		case "signature":
			_, key, _ = ed25519.GenerateKey(rand.Reader)
		case "weak":
			delete(claims, "acr")
		case "stale":
			claims["auth_time"] = now.Add(-10 * time.Minute).Unix()
		}
		signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.EdDSA, Key: key},
			(&jose.SignerOptions{}).WithHeader("kid", p.kid))
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		data, _ := json.Marshal(claims)
		signed, err := signer.Sign(data)
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		raw, err := signed.CompactSerialize()
		if err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		send(map[string]any{"access_token": "fixture-access-token", "token_type": "Bearer", "id_token": raw})
	case "/jwks":
		send(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: p.key.Public(), KeyID: p.kid, Algorithm: "EdDSA", Use: "sig"}}})
	default:
		http.NotFound(w, r)
	}
}

func (p *oidcTestIDP) authorize(t *testing.T, location string) string {
	t.Helper()
	target, err := url.Parse(location)
	if err != nil || target.Scheme != "https" || !strings.HasPrefix(location, p.server.URL+"/") {
		t.Fatal("missing TLS authorization redirect")
	}
	client := *p.server.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, location, nil)
	if err != nil {
		t.Fatal("cannot create fixture authorization request")
	}
	res, err := client.Do(r)
	if err != nil {
		t.Fatal("fixture authorization request failed")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusSeeOther {
		t.Fatal("fixture rejected the authorization parameters")
	}
	cb, err := url.Parse(res.Header.Get("Location"))
	if err != nil {
		t.Fatal("fixture returned invalid callback")
	}
	return cb.RequestURI()
}

func TestWebEnterpriseOIDC(t *testing.T) {
	p := testOIDCProvider(t)
	const org = "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
	const other = "bbbbbbbb-bbbb-4bbb-bbbb-bbbbbbbbbbbb"
	f := newFixtureWithOptions(t, false, func(f *fixture, options *Options) {
		p.path, p.now = options.PublicURL+oidclogin.CallbackPath, f.clock
		secretFile := filepath.Join(t.TempDir(), "client.secret")
		if err := os.WriteFile(secretFile, []byte(testClientSecret), 0600); err != nil {
			t.Fatal(err)
		}
		var err error
		options.OIDC, err = oidclogin.New([]oidclogin.Config{
			{ID: "first", Name: "Fixture First", Organization: org, Issuer: p.server.URL + "/first", ClientID: testClientID, SecretFile: secretFile, MFAContexts: []string{"fixture-mfa"}},
			{ID: "second", Name: "Fixture Second", Organization: org, Issuer: p.server.URL + "/second", ClientID: testClientID, SecretFile: secretFile},
			{ID: "other-org", Name: "Other Organization", Organization: other, Issuer: p.server.URL + "/first", ClientID: testClientID, SecretFile: secretFile},
		}, options.PublicURL, p.server.Client().Transport, f.clock)
		if err != nil {
			t.Fatal(err)
		}
	})
	root := f.create("oidc-root")
	user, err := f.service.Accounts.CreateAccount(t.Context(), accounts.NewAccount{Username: "oidc-member", Email: "same@example.test", Password: syntheticPass}, "user", "")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := f.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	for _, id := range []string{org, other} {
		if _, err := tx.Exec(`INSERT INTO organizations(id,name,owner_id) VALUES(?,?,?)`, id, "Fixture Org", root.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(`INSERT INTO organization_members(organization_id,account_id,role) VALUES(?,?,'admin')`, id, root.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO organization_members(organization_id,account_id,role) VALUES(?,?,'member')`, org, user.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	if _, err := f.db.Exec(`INSERT INTO scim_resources(organization_id,kind,id,external_id,name,active,issuer,client_id)
		VALUES(?,'Users','fixture-staged','synthetic-stable-subject','fixture username',1,?,?)`,
		org, p.server.URL+"/first", testClientID); err != nil {
		t.Fatal(err)
	}

	start := func(b *browserFixture, provider string, link bool) string {
		t.Helper()
		page, path := "/login", "/oidc/start"
		if link {
			page, path = "/me/oidc", "/me/oidc/start"
		}
		csrf := hidden(t, b.get(page, http.StatusOK).body, "csrf")
		forward := b.post(path, url.Values{"csrf": {csrf}, "provider": {provider}}, http.StatusOK)
		href := regexp.MustCompile(`id="oidc-provider-link"[^>]+href="([^"]+)"`).FindStringSubmatch(forward.body)
		if len(href) != 2 || !strings.Contains(forward.header.Get("Content-Security-Policy"), "form-action 'self'") {
			t.Fatal("missing external navigation link or same-origin form policy")
		}
		return p.authorize(t, html.UnescapeString(href[1]))
	}
	confirm := func(b *browserFixture, path string, fields url.Values, status int) {
		t.Helper()
		page := b.get(path, http.StatusOK).body
		fields.Set("csrf", hidden(t, page, "csrf"))
		b.post(path, fields, status)
	}
	setFault := func(fault string) { p.mu.Lock(); p.fault = fault; p.mu.Unlock() }

	local := newBrowser(f)
	local.login(user.Username, syntheticPass, "")
	unauthorized := newBrowser(f)
	unauthorized.get(start(unauthorized, "first", false), http.StatusForbidden)

	cb := start(local, "first", true)
	newBrowser(f).get(cb, http.StatusUnauthorized)
	local.get(cb, http.StatusSeeOther)
	local.get(cb, http.StatusUnauthorized)
	local.post("/me/oidc/confirm", url.Values{"password": {syntheticPass}}, http.StatusForbidden)
	confirm(local, "/me/oidc/confirm", url.Values{"password": {syntheticPass}}, http.StatusSeeOther)
	if body := local.get("/me/oidc", http.StatusOK).body; !strings.Contains(body, "解除关联") {
		t.Fatal("binding not listed")
	}

	var linkedAccount string
	if err := f.db.QueryRow("SELECT account_id FROM scim_resources WHERE id='fixture-staged'").Scan(&linkedAccount); err != nil || linkedAccount != user.ID {
		t.Fatalf("confirmed OIDC association did not bind the provisioned user: %v", err)
	}

	foreign := newBrowser(f)
	foreign.get(start(foreign, "second", false), http.StatusForbidden)
	otherTenant := newBrowser(f)
	otherTenant.get(start(otherTenant, "other-org", false), http.StatusForbidden)
	localPage := local.get("/me/oidc", http.StatusOK).body
	local.post("/me/oidc/start", url.Values{"csrf": {hidden(t, localPage, "csrf")}, "provider": {"other-org"}}, http.StatusForbidden)

	setFault("weak")
	unenrolled := newBrowser(f)
	unenrolled.get(start(unenrolled, "first", false), http.StatusSeeOther)
	confirm(unenrolled, "/oidc/confirm", url.Values{"totp": {"123456"}}, http.StatusForbidden)
	unenrolled.get("/me", http.StatusSeeOther)

	rawSecret, err := auth.NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	key, err := auth.DecodeTOTPSecret(rawSecret)
	if err != nil {
		t.Fatal(err)
	}
	codes, err := f.service.Accounts.EnableTOTP(t.Context(), user.ID, rawSecret, auth.TOTPAt(key, f.clock()))
	if err != nil {
		t.Fatal(err)
	}

	for _, fault := range []string{"nonce", "audience", "azp", "issuer", "expired", "future", "signature"} {
		t.Run(fault, func(t *testing.T) {
			setFault(fault)
			b := newBrowser(f)
			b.get(start(b, "first", false), http.StatusUnauthorized)
			b.get("/me", http.StatusSeeOther)
		})
	}
	setFault("")
	b := newBrowser(f)
	cb = start(b, "first", false)
	callback, _ := url.Parse(cb)
	q := callback.Query()
	wrongProvider := *callback
	wrongProvider.Path = oidclogin.CallbackPath + "/second"
	b.get(wrongProvider.RequestURI(), http.StatusUnauthorized)
	wrongState, err := auth.RandomToken()
	if err != nil {
		t.Fatal(err)
	}
	q.Set("state", wrongState)
	callback.RawQuery = q.Encode()
	b.get(callback.RequestURI(), http.StatusUnauthorized)
	p.rotate(t, "second-key")
	b.get(cb, http.StatusSeeOther)
	confirm(b, "/oidc/confirm", url.Values{}, http.StatusSeeOther)
	b.get("/me", http.StatusOK)
	b.get("/me/organizations/"+other, http.StatusNotFound)
	b.get("/me/enroll", http.StatusForbidden)
	b.get("/admin", http.StatusForbidden)
	orgPage := b.get("/me/organizations", http.StatusOK).body
	b.post("/me/organizations", url.Values{"csrf": {hidden(t, orgPage, "csrf")}, "action": {"accept"}}, http.StatusForbidden)

	setFault("weak")
	weak := newBrowser(f)
	weak.get(start(weak, "first", false), http.StatusSeeOther)
	weak.get("/me", http.StatusSeeOther)
	confirm(weak, "/oidc/confirm", url.Values{}, http.StatusUnauthorized)
	confirm(weak, "/oidc/confirm", url.Values{"totp": {codes[0]}}, http.StatusSeeOther)
	weak.get("/me", http.StatusOK)
	localRecovery := newBrowser(f)
	localRecovery.login(user.Username, syntheticPass, codes[1])

	setFault("stale")
	stale := newBrowser(f)
	stale.get(start(stale, "first", false), http.StatusSeeOther)
	confirm(stale, "/oidc/confirm", url.Values{}, http.StatusUnauthorized)
	if _, err := f.db.Exec(`INSERT INTO organization_members(organization_id,account_id,role) VALUES(?,?,'member')`, other, user.ID); err != nil {
		t.Fatal(err)
	}
	b.get("/me", http.StatusSeeOther)
	weak.get("/me", http.StatusSeeOther)
	multi := newBrowser(f)
	multi.get(start(multi, "first", false), http.StatusForbidden)
	if _, err := f.db.Exec(`DELETE FROM organization_members WHERE organization_id=? AND account_id=?`, other, user.ID); err != nil {
		t.Fatal(err)
	}
	b.get("/me", http.StatusSeeOther)

	setFault("")
	restored := newBrowser(f)
	restored.get(start(restored, "first", false), http.StatusSeeOther)
	confirm(restored, "/oidc/confirm", url.Values{}, http.StatusSeeOther)
	page := localRecovery.get("/me/oidc", http.StatusOK).body
	localRecovery.post("/me/oidc/unlink", url.Values{"csrf": {hidden(t, page, "csrf")}, "link": {hidden(t, page, "link")}}, http.StatusSeeOther)
	restored.get("/me", http.StatusSeeOther)

	replay := newBrowser(f)
	token := hidden(t, replay.get("/login", http.StatusOK).body, "csrf")
	vals := url.Values{"csrf": {token}, "username": {user.Username}, "password": {syntheticPass}, "totp": {codes[0]}}
	replay.post("/login", vals, http.StatusUnauthorized)

	p.mu.Lock()
	p.offline = true
	p.mu.Unlock()
	emergency := newBrowser(f)
	loginPage := emergency.get("/login", http.StatusOK).body
	emergency.post("/oidc/start", url.Values{"csrf": {hidden(t, loginPage, "csrf")}, "provider": {"first"}}, http.StatusServiceUnavailable)
	emergency.login(root.Username, syntheticPass, "")
	emergency.get("/admin", http.StatusOK)
	var events int
	if err := f.db.QueryRow(`SELECT count(*) FROM audit WHERE organization_id=? AND actor_id=?
		AND action IN ('auth.oidc.link','auth.oidc.login','auth.oidc.unlink') AND outcome='ok'`,
		org, user.ID).Scan(&events); err != nil || events != 5 {
		t.Fatal("enterprise login and association audit events missing")
	}
	f.assertLogSafe(testClientSecret, rawSecret, codes[0], codes[1], "fixture-access-token", "synthetic-stable-subject",
		wrongState, q.Get("code"), q.Get("state"))
}
