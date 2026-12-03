package oidclogin

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/crewjam/saml"
	"golang.org/x/oauth2"
)

const CallbackPath = "/oidc/callback"
const Lifetime = 5 * time.Minute

var providerID = regexp.MustCompile("^[a-zA-Z0-9_-]{1,64}$")
var errProvider = errors.New("OIDC provider unavailable or returned an invalid response")

type Config struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Organization string   `json:"organization"`
	Issuer       string   `json:"issuer"`
	ClientID     string   `json:"client_id"`
	SecretFile   string   `json:"client_secret_file"`
	MFAContexts  []string `json:"mfa_acr"`
}

type Registry struct {
	providers map[string]*Provider
	ids       []string
}

type Provider struct {
	ldap                                     *directory
	SAML                                     *saml.ServiceProvider
	ID, Name, Organization, Issuer, ClientID string
	mfaContexts                              []string
	oauth                                    oauth2.Config
	client                                   *http.Client
	now                                      func() time.Time
}

func (p *Provider) Protocol() string {
	return ProtocolForIssuer(p.Issuer)
}

func ProtocolForIssuer(issuer string) string {
	if strings.HasPrefix(issuer, "urn:quietdesk:ldap:") {
		return "ldap"
	}
	if strings.HasPrefix(issuer, "urn:quietdesk:saml:") {
		return "saml"
	}
	return "oidc"
}

type Identity struct {
	Subject string
	ACR     string
}

func httpsURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Scheme == "https" && u.Hostname() != "" && u.User == nil && u.Fragment == ""
}

func Load(path, publicURL string) (*Registry, error) {
	if path == "" {
		return nil, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open OIDC configuration")
	}
	defer file.Close()
	var configs []Config
	decoder := json.NewDecoder(io.LimitReader(file, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&configs); err != nil || decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("invalid OIDC configuration JSON")
	}
	return New(configs, publicURL, http.DefaultTransport, time.Now)
}

func New(configs []Config, publicURL string, transport http.RoundTripper, now func() time.Time) (*Registry, error) {
	if len(configs) == 0 {
		return nil, nil
	}
	if !httpsURL(publicURL) {
		return nil, errors.New("OIDC requires a public HTTPS origin")
	}
	origin, _ := url.Parse(publicURL)
	if (origin.Path != "" && origin.Path != "/") || origin.ForceQuery || origin.RawQuery != "" {
		return nil, errors.New("OIDC requires a public HTTPS origin")
	}
	origin.RawPath = ""
	client := &http.Client{Transport: transport, Timeout: 7 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	reg := &Registry{providers: make(map[string]*Provider)}
	type tenant struct{ org, issuer string }
	seen := make(map[tenant]bool)
	for _, c := range configs {
		issuer, _ := url.Parse(c.Issuer)
		key := tenant{c.Organization, c.Issuer}
		if !providerID.MatchString(c.ID) || c.Name == "" || c.Organization == "" || c.ClientID == "" ||
			!httpsURL(c.Issuer) || issuer.ForceQuery || issuer.RawQuery != "" || reg.providers[c.ID] != nil || seen[key] {
			return nil, errors.New("invalid or duplicate OIDC provider configuration")
		}
		secret, err := readClientSecret(c.SecretFile)
		if err != nil {
			return nil, err
		}
		origin.Path = CallbackPath + "/" + c.ID
		seen[key] = true
		reg.ids = append(reg.ids, c.ID)
		reg.providers[c.ID] = &Provider{
			ID: c.ID, Name: c.Name, Organization: c.Organization, Issuer: c.Issuer, ClientID: c.ClientID,
			mfaContexts: slices.Clone(c.MFAContexts), client: client, now: now,
			oauth: oauth2.Config{ClientID: c.ClientID, ClientSecret: secret, RedirectURL: origin.String(), Scopes: []string{oidc.ScopeOpenID}},
		}
	}
	return reg, nil
}

func (r *Registry) Get(id string) *Provider {
	if r == nil {
		return nil
	}
	return r.providers[id]
}

func (r *Registry) List() []*Provider {
	var result []*Provider
	if r != nil {
		for _, id := range r.ids {
			result = append(result, r.providers[id])
		}
	}
	return result
}

func (p *Provider) discover(ctx context.Context) (*oidc.Provider, error) {
	provider, err := oidc.NewProvider(ctx, p.Issuer)
	if err != nil {
		return nil, errProvider
	}
	var meta struct {
		JWKS string `json:"jwks_uri"`
	}
	endpoint := provider.Endpoint()
	if provider.Claims(&meta) != nil || !httpsURL(meta.JWKS) || !httpsURL(endpoint.AuthURL) || !httpsURL(endpoint.TokenURL) {
		return nil, errProvider
	}
	return provider, nil
}

func (p *Provider) Authorization(ctx context.Context, state, nonce, verifier string) (string, error) {
	provider, err := p.discover(oidc.ClientContext(ctx, p.client))
	if err != nil {
		return "", err
	}
	oauth := p.oauth
	oauth.Endpoint = provider.Endpoint()
	options := []oauth2.AuthCodeOption{oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)}
	if len(p.mfaContexts) > 0 {
		options = append(options, oauth2.SetAuthURLParam("acr_values", strings.Join(p.mfaContexts, " ")), oauth2.SetAuthURLParam("max_age", "300"))
	}
	return oauth.AuthCodeURL(state, options...), nil
}

func (p *Provider) Exchange(ctx context.Context, code, nonce, verifier string) (Identity, error) {
	ctx, cancel := context.WithTimeout(oidc.ClientContext(ctx, p.client), 20*time.Second)
	defer cancel()
	provider, err := p.discover(ctx)
	if err != nil {
		return Identity{}, err
	}
	oauth := p.oauth
	oauth.Endpoint = provider.Endpoint()
	token, err := oauth.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return Identity{}, errProvider
	}
	raw, _ := token.Extra("id_token").(string)
	verified, err := provider.VerifierContext(ctx, &oidc.Config{ClientID: p.ClientID, Now: p.now}).Verify(ctx, raw)
	if err != nil {
		return Identity{}, errProvider
	}
	var claims struct {
		Party    string `json:"azp"`
		ACR      string `json:"acr"`
		AuthTime int64  `json:"auth_time"`
	}
	now := p.now()
	if verified.Claims(&claims) != nil || verified.Issuer != p.Issuer || len(verified.Subject) == 0 || len(verified.Subject) > 255 ||
		len(verified.Audience) != 1 || (claims.Party != "" && claims.Party != p.ClientID) ||
		!verified.Expiry.After(now) || verified.IssuedAt.After(verified.Expiry) ||
		verified.IssuedAt.Before(now.Add(-Lifetime)) || verified.IssuedAt.After(now.Add(time.Minute)) ||
		subtle.ConstantTimeCompare([]byte(nonce), []byte(verified.Nonce)) != 1 {
		return Identity{}, errProvider
	}
	if verified.AccessTokenHash != "" && verified.VerifyAccessToken(token.AccessToken) != nil {
		return Identity{}, errProvider
	}
	fresh := claims.AuthTime >= now.Add(-Lifetime).Unix() && claims.AuthTime <= verified.IssuedAt.Unix()
	identity := Identity{Subject: verified.Subject}
	if fresh {
		identity.ACR = claims.ACR
	}
	return identity, nil
}

func (p *Provider) TrustsACR(acr string) bool {
	return acr != "" && slices.Contains(p.mfaContexts, acr)
}
