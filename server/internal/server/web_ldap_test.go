package server

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ldapfixture "github.com/glauth/ldap"

	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/oidclogin"
)

const fixtureUsers = "ou=people,dc=example,dc=test"
const fixtureLookupDN = "cn=lookup,dc=example,dc=test"
const fixturePersonDN = "uid=member," + fixtureUsers
const fixtureGroupDN = "cn=quietdesk,ou=groups,dc=example,dc=test"
const fixtureDirectoryID = "fedcba98-7654-4321-abcd-fedcba987654"
const fixtureLookupPassword = "synthetic directory lookup password"
const fixtureUserPassword = "synthetic directory user password"

type ldapDirectoryFixture struct {
	group atomic.Bool
	binds atomic.Int64
}

func (d *ldapDirectoryFixture) Bind(dn, password string, _ net.Conn) (ldapfixture.LDAPResultCode, error) {
	d.binds.Add(1)
	if dn == fixtureLookupDN && password == fixtureLookupPassword || dn == fixturePersonDN && password == fixtureUserPassword {
		return ldapfixture.LDAPResultSuccess, nil
	}
	return ldapfixture.LDAPResultInvalidCredentials, nil
}

func (d *ldapDirectoryFixture) Search(dn string, request ldapfixture.SearchRequest, _ net.Conn) (ldapfixture.ServerSearchResult, error) {
	if dn != fixtureLookupDN {
		return ldapfixture.ServerSearchResult{ResultCode: ldapfixture.LDAPResultInsufficientAccessRights}, errors.New("synthetic access denied")
	}
	entry := func(dn string, attrs map[string]string) *ldapfixture.Entry {
		e := &ldapfixture.Entry{DN: dn}
		for name, value := range attrs {
			e.Attributes = append(e.Attributes, &ldapfixture.EntryAttribute{Name: name, Values: []string{value}})
		}
		return e
	}
	result := ldapfixture.ServerSearchResult{ResultCode: ldapfixture.LDAPResultSuccess}
	switch request.BaseDN {
	case fixtureUsers:
		result.Entries = []*ldapfixture.Entry{entry(fixturePersonDN, map[string]string{
			"objectClass": "person", "uid": "member", "entryUUID": fixtureDirectoryID, "mail": "shared@example.test",
		})}
	case fixtureGroupDN:
		if d.group.Load() {
			result.Entries = []*ldapfixture.Entry{entry(fixtureGroupDN, map[string]string{"objectClass": "groupOfNames", "member": fixturePersonDN})}
		}
	}
	return result, nil
}

func directoryTLSFixture(t *testing.T) (*ldapDirectoryFixture, string, []byte, *atomic.Bool) {
	t.Helper()
	caKey, ca := samlFixtureKey(t, 10)
	ca.IsCA, ca.BasicConstraintsValid = true, true
	ca.KeyUsage |= x509.KeyUsageCertSign
	caBytes, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, err = x509.ParseCertificate(caBytes)
	if err != nil {
		t.Fatal(err)
	}
	leafKey, template := samlFixtureKey(t, 11)
	template.IPAddresses = []net.IP{net.ParseIP("127.0.0.1")}
	template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	makeLeaf := func() *tls.Certificate {
		cert, err := x509.CreateCertificate(rand.Reader, template, ca, &leafKey.PublicKey, caKey)
		if err != nil {
			t.Fatal(err)
		}
		return &tls.Certificate{Certificate: [][]byte{cert, caBytes}, PrivateKey: leafKey}
	}
	valid := makeLeaf()
	template.SerialNumber = big.NewInt(12)
	template.NotBefore, template.NotAfter = time.Now().Add(-2*time.Hour), time.Now().Add(-time.Hour)
	expired := makeLeaf()
	shouldExpire := &atomic.Bool{}
	listener, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{MinVersion: tls.VersionTLS12,
		GetCertificate: func(*tls.ClientHelloInfo) (*tls.Certificate, error) {
			if shouldExpire.Load() {
				return expired, nil
			}
			return valid, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	data := &ldapDirectoryFixture{}
	data.group.Store(true)
	server := ldapfixture.NewServer()
	server.EnforceLDAP = true
	server.BindFunc("", data)
	server.SearchFunc("", data)
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	t.Cleanup(func() {
		server.Close()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return data, "ldaps://" + listener.Addr().String(), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caBytes}), shouldExpire
}

func TestWebEnterpriseLDAP(t *testing.T) {
	const org = "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
	const other = "bbbbbbbb-bbbb-4bbb-bbbb-bbbbbbbbbbbb"
	directory, endpoint, ca, expired := directoryTLSFixture(t)
	f := newFixtureWithOptions(t, false, func(f *fixture, options *Options) {
		dir := t.TempDir()
		certificate := filepath.Join(dir, "fixture-ca.pem")
		password := filepath.Join(dir, "fixture-bind-password")
		config := filepath.Join(dir, "ldap.json")
		for path, content := range map[string][]byte{certificate: ca, password: []byte(fixtureLookupPassword)} {
			if err := os.WriteFile(path, content, 0600); err != nil {
				t.Fatal(err)
			}
		}
		var entries []map[string]any
		for index, organization := range []string{org, other} {
			entries = append(entries, map[string]any{
				"id": []string{"first", "second"}[index], "name": "Synthetic Directory", "organization": organization,
				"url": endpoint, "ca_file": certificate, "bind_dn": fixtureLookupDN, "bind_password_file": password,
				"users_base_dn": fixtureUsers, "login_group_dns": []string{fixtureGroupDN},
			})
		}
		raw, err := json.Marshal(entries)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(config, raw, 0600); err != nil {
			t.Fatal(err)
		}
		options.OIDC, err = oidclogin.LoadLDAP(config, options.PublicURL, nil)
		if err != nil {
			t.Fatal(err)
		}
	})
	root := f.create("ldap-local-root")
	member, err := f.service.Accounts.CreateAccount(t.Context(), accounts.NewAccount{
		Username: "ldap-member", Email: "shared@example.test", Password: syntheticPass,
	}, "user", "")
	if err != nil {
		t.Fatal(err)
	}
	tx, err := f.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO organizations(id,name,owner_id) VALUES(?1,'LDAP First',?3),(?2,'LDAP Second',?3);
		INSERT INTO organization_members VALUES(?1,?3,'member'),(?2,?3,'member'),(?1,?4,'member')`, org, other, root.ID, member.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	start := func(b *browserFixture, provider, user, password string, local bool, status int) {
		t.Helper()
		page, path := "/login", "/oidc/start"
		if local {
			page, path = "/me/oidc", "/me/oidc/start"
		}
		form := b.post(path, url.Values{"csrf": {hidden(t, b.get(page, http.StatusOK).body, "csrf")}, "provider": {provider}}, http.StatusOK)
		b.post(path, url.Values{"csrf": {hidden(t, form.body, "csrf")}, "provider": {provider}, "directory_attempt": {"1"},
			"directory_username": {user}, "directory_password": {password}}, status)
	}
	confirm := func(b *browserFixture, path string, fields url.Values, status int) {
		t.Helper()
		fields.Set("csrf", hidden(t, b.get(path, http.StatusOK).body, "csrf"))
		b.post(path, fields, status)
	}

	local := newBrowser(f)
	local.login(member.Username, syntheticPass, "")
	start(local, "first", "member", fixtureUserPassword, true, http.StatusSeeOther)
	confirm(local, "/me/oidc/confirm", url.Values{"password": {syntheticPass}}, http.StatusSeeOther)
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
	login := newBrowser(f)
	start(login, "first", "member", fixtureUserPassword, false, http.StatusSeeOther)
	confirm(login, "/oidc/confirm", url.Values{}, http.StatusUnauthorized)
	confirm(login, "/oidc/confirm", url.Values{"totp": {codes[0]}}, http.StatusSeeOther)
	login.get("/me", http.StatusOK)
	login.get("/me/organizations/"+other, http.StatusNotFound)
	start(newBrowser(f), "second", "member", fixtureUserPassword, false, http.StatusForbidden)
	start(newBrowser(f), "first", "member", "wrong synthetic password", false, http.StatusUnauthorized)
	start(newBrowser(f), "first", "member)(uid=*", fixtureUserPassword, false, http.StatusUnauthorized)

	directory.group.Store(false)
	start(newBrowser(f), "first", "member", fixtureUserPassword, false, http.StatusUnauthorized)
	directory.group.Store(true)
	binds := directory.binds.Load()
	expired.Store(true)
	start(newBrowser(f), "first", "member", fixtureUserPassword, false, http.StatusUnauthorized)
	if directory.binds.Load() != binds {
		t.Fatal("expired directory certificate allowed a bind")
	}

	var events int
	if err := f.db.QueryRow(`SELECT count(*) FROM audit WHERE organization_id=? AND action IN ('auth.ldap.link','auth.ldap.login')`, org).
		Scan(&events); err != nil || events != 2 {
		t.Fatalf("expected two scoped LDAP events, got %d: %v", events, err)
	}
	var leak int
	if err := f.db.QueryRow(`SELECT count(*) FROM audit WHERE action LIKE 'auth.ldap.%' AND
		(detail_json LIKE ?1 OR detail_json LIKE ?2 OR detail_json LIKE ?3)`, "%"+fixtureUserPassword+"%", "%"+fixtureLookupPassword+"%", "%"+fixtureDirectoryID+"%").
		Scan(&leak); err != nil || leak != 0 {
		t.Fatalf("directory details in audit: %d, %v", leak, err)
	}
	f.assertLogSafe(fixtureDirectoryID, fixtureLookupPassword, fixtureUserPassword, secret, codes[0])
	if strings.Contains(login.get("/me", http.StatusOK).body, fixtureDirectoryID) {
		t.Fatal("directory identifier leaked to account page")
	}
}
