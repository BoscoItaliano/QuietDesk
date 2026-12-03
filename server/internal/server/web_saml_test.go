package server

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/xml"
	"html"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/beevik/etree"
	"github.com/crewjam/saml"

	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/oidclogin"
)

type samlSPFixture map[string]*saml.EntityDescriptor

func (m samlSPFixture) GetServiceProvider(_ *http.Request, entityID string) (*saml.EntityDescriptor, error) {
	return m[entityID], nil
}

func samlFixtureKey(t *testing.T, serial int64) (*rsa.PrivateKey, *x509.Certificate) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{SerialNumber: big.NewInt(serial),
		Subject: pkix.Name{CommonName: "synthetic IdP"}, NotBefore: now.Add(-time.Hour),
		NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
	data, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(data)
	if err != nil {
		t.Fatal(err)
	}
	return key, cert
}

func TestWebEnterpriseSAML(t *testing.T) {
	const org = "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
	const other = "bbbbbbbb-bbbb-4bbb-bbbb-bbbbbbbbbbbb"
	const persistentID = "synthetic-persistent-name-id"
	idpEndpoint, _ := url.Parse("https://saml-idp.example.test/sso")
	idpEntity, _ := url.Parse("https://saml-idp.example.test/metadata")
	firstKey, firstCert := samlFixtureKey(t, 1)
	secondKey, secondCert := samlFixtureKey(t, 2)
	foreignKey, foreignCert := samlFixtureKey(t, 3)
	sps := make(samlSPFixture)
	idp := &saml.IdentityProvider{Key: firstKey, Certificate: firstCert, SSOURL: *idpEndpoint, MetadataURL: *idpEntity, ServiceProviderProvider: sps}
	f := newFixtureWithOptions(t, false, func(f *fixture, options *Options) {
		dir := t.TempDir()
		metadataPath := filepath.Join(dir, "metadata.xml")
		c := idp.Metadata()
		rollover := *idp
		rollover.Key, rollover.Certificate = secondKey, secondCert
		c.IDPSSODescriptors[0].KeyDescriptors = append(c.IDPSSODescriptors[0].KeyDescriptors, rollover.Metadata().IDPSSODescriptors[0].KeyDescriptors[0])
		data, err := xml.Marshal(c)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(metadataPath, data, 0600); err != nil {
			t.Fatal(err)
		}
		var providers []map[string]string
		for index, id := range []string{org, other} {
			provider := []string{"first", "second"}[index]
			entity := options.PublicURL + "/saml/sp/" + provider
			acs, _ := url.Parse(options.PublicURL + oidclogin.SAMLCallbackPath + "/" + provider)
			sp := saml.ServiceProvider{EntityID: entity, AcsURL: *acs, AuthnNameIDFormat: saml.PersistentNameIDFormat}
			sps[entity] = sp.Metadata()
			providers = append(providers, map[string]string{"id": provider, "name": "Synthetic " + provider, "organization": id,
				"sp_entity_id": entity, "idp_entity_id": idpEntity.String(), "idp_metadata_file": metadataPath})
		}
		cfgPath := filepath.Join(dir, "saml.json")
		encoded, err := json.Marshal(providers)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(cfgPath, encoded, 0600); err != nil {
			t.Fatal(err)
		}
		options.OIDC, err = oidclogin.LoadSAML(cfgPath, options.PublicURL, nil)
		if err != nil {
			t.Fatal(err)
		}
	})
	root := f.create("saml-local-root")
	member, err := f.service.Accounts.CreateAccount(t.Context(), accounts.NewAccount{
		Username: "saml-member", Email: "shared@example.test", Password: syntheticPass,
	}, "user", "")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := f.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO organizations(id,name,owner_id) VALUES(?1,'SAML First',?3),(?2,'SAML Second',?3);
		INSERT INTO organization_members VALUES(?1,?3,'member'),(?2,?3,'member'),(?1,?4,'member')`, org, other, root.ID, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	makeAssertion := func(b *browserFixture, provider string, linking bool, fault string) url.Values {
		t.Helper()
		page, start := "/login", "/oidc/start"
		if linking {
			page, start = "/me/oidc", "/me/oidc/start"
		}
		forward := b.post(start, url.Values{"csrf": {hidden(t, b.get(page, http.StatusOK).body, "csrf")}, "provider": {provider}}, http.StatusOK)
		href := regexp.MustCompile(`id="oidc-provider-link"[^>]+href="([^"]+)"`).FindStringSubmatch(forward.body)
		if len(href) != 2 {
			t.Fatal("missing SAML forwarding URL")
		}
		idpRequest := httptest.NewRequest("GET", html.UnescapeString(href[1]), nil)
		req, err := saml.NewIdpAuthnRequest(idp, idpRequest)
		if err != nil {
			t.Fatal(err)
		}
		if err := req.Validate(); err != nil {
			t.Fatal(err)
		}
		now := time.Now()
		err = saml.DefaultAssertionMaker{}.MakeAssertion(req, &saml.Session{ID: persistentID, UserEmail: "shared@example.test",
			UserName: "synthetic", CreateTime: now, ExpireTime: now.Add(time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
		req.Assertion.Subject.NameID.Format = string(saml.PersistentNameIDFormat)
		req.Assertion.Subject.NameID.Value = persistentID
		switch fault {
		case "request":
			req.Assertion.Subject.SubjectConfirmations[0].SubjectConfirmationData.InResponseTo = "other-request"
		case "audience":
			req.Assertion.Conditions.AudienceRestrictions[0].Audience.Value = "another-tenant"
		case "transient":
			req.Assertion.Subject.NameID.Format = string(saml.TransientNameIDFormat)
		case "unsigned":
			req.AssertionEl = req.Assertion.Element()
		}
		if err := req.MakeResponse(); err != nil {
			t.Fatal(err)
		}
		doc := etree.NewDocument()
		doc.SetRoot(req.ResponseEl)
		raw, err := doc.WriteToBytes()
		if err != nil {
			t.Fatal(err)
		}
		return url.Values{"RelayState": {req.RelayState}, "SAMLResponse": {base64.StdEncoding.EncodeToString(raw)}}
	}
	// The SAML response uses a cross-site POST. Send it without any browser cookies.
	acs := func(provider string, fields url.Values, status int) {
		t.Helper()
		_ = newBrowser(f).post(oidclogin.SAMLCallbackPath+"/"+provider, fields, status)
	}
	confirm := func(b *browserFixture, path string, fields url.Values, status int) {
		t.Helper()
		fields.Set("csrf", hidden(t, b.get(path, http.StatusOK).body, "csrf"))
		b.post(path, fields, status)
	}

	local := newBrowser(f)
	local.login(member.Username, syntheticPass, "")
	payload := makeAssertion(local, "first", true, "")
	acs("second", payload, http.StatusUnauthorized)
	acs("first", payload, http.StatusSeeOther)
	newBrowser(f).get("/oidc/confirm", http.StatusUnauthorized)
	confirm(local, "/me/oidc/confirm", url.Values{"password": {syntheticPass}}, http.StatusSeeOther)
	acs("first", payload, http.StatusUnauthorized)

	secret, err := auth.NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	key, err := auth.DecodeTOTPSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	codes, err := f.service.Accounts.EnableTOTP(t.Context(), member.ID, secret, auth.TOTPAt(key, f.clock()))
	if err != nil {
		t.Fatal(err)
	}
	idp.Key, idp.Certificate = secondKey, secondCert
	browser := newBrowser(f)
	payload = makeAssertion(browser, "first", false, "")
	acs("first", payload, http.StatusSeeOther)
	confirm(browser, "/oidc/confirm", url.Values{}, http.StatusUnauthorized)
	confirm(browser, "/oidc/confirm", url.Values{"totp": {codes[0]}}, http.StatusSeeOther)
	browser.get("/me", http.StatusOK)
	browser.get("/me/organizations/"+other, http.StatusNotFound)
	acs("second", makeAssertion(newBrowser(f), "second", false, ""), http.StatusForbidden)
	for _, fault := range []string{"request", "audience", "transient", "unsigned"} {
		acs("first", makeAssertion(newBrowser(f), "first", false, fault), http.StatusUnauthorized)
	}
	idp.Key, idp.Certificate = foreignKey, foreignCert
	acs("first", makeAssertion(newBrowser(f), "first", false, ""), http.StatusUnauthorized)
	admin := newBrowser(f)
	admin.login(root.Username, syntheticPass, "")
	admin.get("/admin", http.StatusOK)

	var events int
	if err := f.db.QueryRow(`SELECT count(*) FROM audit WHERE organization_id=? AND action IN ('auth.saml.link','auth.saml.login')`,
		org).Scan(&events); err != nil || events != 2 {
		t.Fatalf("expected scoped SAML success events, got %d: %v", events, err)
	}
	f.assertLogSafe(persistentID, secret, codes[0], payload.Get("RelayState"), payload.Get("SAMLResponse"))
}
