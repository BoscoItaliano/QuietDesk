package scim

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"os"

	"quietdesk/account/wire"
	"quietdesk/server/internal/oidclogin"
)

type tenant struct {
	Organization string `json:"organization_id"`
	Provider     string `json:"oidc_provider"`
	TokenHash    string `json:"token_sha256"`
	digest       []byte
	issuer       string
	client       string
}

type Config struct {
	tenants map[string]tenant
	origin  string
}

func Load(path, publicURL string, oidc *oidclogin.Registry) (*Config, error) {
	if path == "" {
		return nil, nil
	}
	invalid := errors.New("invalid SCIM configuration")
	u, err := url.Parse(publicURL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return nil, errors.New("SCIM requires a public HTTPS origin")
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, invalid
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 1<<20 {
		return nil, invalid
	}
	var entries []tenant
	d := json.NewDecoder(io.LimitReader(f, 1<<20))
	d.DisallowUnknownFields()
	if d.Decode(&entries) != nil || d.Decode(new(any)) != io.EOF {
		return nil, invalid
	}
	cfg := &Config{tenants: make(map[string]tenant), origin: u.Scheme + "://" + u.Host}
	seen := make(map[[sha256.Size]byte]bool)
	for _, t := range entries {
		p := oidc.Get(t.Provider)
		digest, err := hex.DecodeString(t.TokenHash)
		if !wire.ValidUUID(t.Organization) || p == nil || p.Organization != t.Organization || p.Protocol() != "oidc" ||
			err != nil || len(digest) != sha256.Size || seen[[sha256.Size]byte(digest)] ||
			cfg.tenants[t.Organization].Organization != "" {
			return nil, invalid
		}
		seen[[sha256.Size]byte(digest)] = true
		t.digest, t.issuer, t.client = digest, p.Issuer, p.ClientID
		cfg.tenants[t.Organization] = t
	}
	return cfg, nil
}
