package oidclogin

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/url"
	"strings"
	"time"

	"github.com/go-ldap/ldap/v3"
	"quietdesk/account/wire"
)

const directoryTimeout = 8 * time.Second

type ldapConfig struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Organization string   `json:"organization"`
	URL          string   `json:"url"`
	CABundle     string   `json:"ca_file"`
	BindDN       string   `json:"bind_dn"`
	SecretFile   string   `json:"bind_password_file"`
	UsersBase    string   `json:"users_base_dn"`
	Groups       []string `json:"login_group_dns"`
}

type directory struct {
	address, bindDN, password, usersBase string
	groups                               []string
	tls                                  *tls.Config
}

func LoadLDAP(path, publicURL string, registry *Registry) (*Registry, error) {
	if path == "" {
		return registry, nil
	}
	invalid := errors.New("invalid LDAP configuration")
	var configs []ldapConfig
	if _, err := sourceOrigin(publicURL); err != nil || readSourceConfig(path, &configs) != nil {
		return nil, invalid
	}
	for _, c := range configs {
		u, err := url.Parse(c.URL)
		if err != nil || u.Scheme != "ldaps" || u.Hostname() == "" || u.User != nil ||
			u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") ||
			len(c.Groups) == 0 || len(c.Groups) > 16 || !directoryDN(c.BindDN) || !directoryDN(c.UsersBase) {
			return nil, invalid
		}
		for _, group := range c.Groups {
			if !directoryDN(group) {
				return nil, invalid
			}
		}
		ca, err := readSourceFile(c.CABundle, 1<<20)
		roots := x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(ca) {
			return nil, invalid
		}
		password, err := readClientSecret(c.SecretFile)
		if err != nil {
			return nil, invalid
		}
		port := u.Port()
		if port == "" {
			port = "636"
		}
		d := &directory{address: net.JoinHostPort(u.Hostname(), port), bindDN: c.BindDN, password: password, usersBase: c.UsersBase,
			groups: c.Groups, tls: &tls.Config{RootCAs: roots, ServerName: u.Hostname(), MinVersion: tls.VersionTLS12}}
		registry, err = addSource(registry, &Provider{ID: c.ID, Name: c.Name, Organization: c.Organization,
			Issuer: "urn:quietdesk:ldap:" + c.ID, ClientID: d.address + "/" + c.UsersBase, ldap: d})
		if err != nil {
			return nil, invalid
		}
	}
	return registry, nil
}

func directoryDN(raw string) bool {
	dn, err := ldap.ParseDN(raw)
	return err == nil && len(dn.RDNs) > 0 && len(raw) <= 1024
}

func (p *Provider) LDAPIdentity(ctx context.Context, username, password string) (Identity, error) {
	if username == "" || len(username) > 255 || password == "" || len(password) > 1024 {
		return Identity{}, errProvider
	}
	d := p.ldap
	ctx, cancel := context.WithTimeout(ctx, directoryTimeout)
	defer cancel()
	netConn, err := (&net.Dialer{}).DialContext(ctx, "tcp", d.address)
	if err != nil {
		return Identity{}, errProvider
	}
	defer netConn.Close()
	stop := context.AfterFunc(ctx, func() { _ = netConn.Close() })
	defer stop()
	tlsConn := tls.Client(netConn, d.tls)
	if tlsConn.HandshakeContext(ctx) != nil {
		return Identity{}, errProvider
	}
	conn := ldap.NewConn(tlsConn, true)
	conn.Start()
	defer conn.Close()
	conn.SetTimeout(directoryTimeout)
	if conn.Bind(d.bindDN, d.password) != nil {
		return Identity{}, errProvider
	}
	user, err := conn.Search(ldap.NewSearchRequest(d.usersBase, ldap.ScopeWholeSubtree, ldap.NeverDerefAliases,
		2, 4, false, "(&(objectClass=person)(uid="+ldap.EscapeFilter(username)+"))", []string{"entryUUID", "uid"}, nil))
	if err != nil || len(user.Entries) != 1 {
		return Identity{}, errProvider
	}
	entry := user.Entries[0]
	identifiers := entry.GetEqualFoldAttributeValues("entryUUID")
	uids := entry.GetEqualFoldAttributeValues("uid")
	if len(uids) != 1 || !strings.EqualFold(uids[0], username) || len(identifiers) != 1 || !wire.ValidUUID(strings.ToLower(identifiers[0])) || !directoryDN(entry.DN) {
		return Identity{}, errProvider
	}
	allowed := false
	for _, group := range d.groups {
		found, err := conn.Search(ldap.NewSearchRequest(group, ldap.ScopeBaseObject, ldap.NeverDerefAliases,
			1, 4, false, "(&(objectClass=groupOfNames)(member="+ldap.EscapeFilter(entry.DN)+"))", []string{"1.1"}, nil))
		if ldap.IsErrorWithCode(err, ldap.LDAPResultNoSuchObject) {
			continue
		}
		if err != nil {
			return Identity{}, errProvider
		}
		if len(found.Entries) == 1 {
			allowed = true
			break
		}
	}
	if !allowed || conn.Bind(entry.DN, password) != nil {
		return Identity{}, errProvider
	}
	return Identity{Subject: strings.ToLower(identifiers[0])}, nil
}
