package lineprovider

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"quietdesk/server/internal/outbound"
)

func TestHeadscaleIssuesForExactUserAndRevokesByProviderID(t *testing.T) {
	const apiKey = "synthetic-headscale-bearer"
	var issued atomic.Int64
	var revoked atomic.Bool
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+apiKey {
			t.Error("missing Headscale Bearer authentication")
		}
		switch r.Method + " " + r.URL.Path {
		case "GET /control/api/v1/user":
			if r.URL.Query().Get("name") != "operator" {
				t.Error("wrong username query")
			}
			json.NewEncoder(w).Encode(map[string]any{"users": []map[string]string{{"id": "8", "name": "operator"}}})
		case "POST /control/api/v1/preauthkey":
			var request struct {
				User       string    `json:"user"`
				Reusable   *bool     `json:"reusable"`
				Ephemeral  *bool     `json:"ephemeral"`
				Expiration time.Time `json:"expiration"`
			}
			delta := time.Now().Add(keyLifetime)
			if json.NewDecoder(r.Body).Decode(&request) != nil || request.User != "8" ||
				request.Reusable == nil || *request.Reusable || request.Ephemeral == nil || *request.Ephemeral ||
				request.Expiration.Before(delta.Add(-2*time.Second)) || request.Expiration.After(delta) ||
				request.Expiration.Location() != time.UTC || request.Expiration.Nanosecond() != 0 {
				t.Error("invalid Headscale one-use key request or expiry")
			}
			issued.Store(request.Expiration.Unix())
			json.NewEncoder(w).Encode(map[string]any{"preAuthKey": map[string]any{
				"id": "42", "key": "synthetic-headscale-enrollment", "expiration": request.Expiration,
			}})
		case "DELETE /control/api/v1/preauthkey":
			if r.URL.Query().Get("id") != "42" {
				t.Error("revoke did not receive the provider's key ID")
			}
			revoked.Store(true)
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Error("unexpected Headscale request")
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fixture.Close)
	cfg := Config{Kind: "headscale", ControlURL: fixture.URL + "/control", APIKey: apiKey, User: "operator"}
	lease, err := issue(context.Background(), cfg, fixture.Client())
	if err != nil || lease.Key != "synthetic-headscale-enrollment" || lease.ExpiresAt != issued.Load() || !lease.CanRevoke() {
		t.Fatalf("Headscale issue failed or returned the wrong lease: %v", err)
	}
	if err := revoke(context.Background(), cfg, lease, fixture.Client()); err != nil || !revoked.Load() {
		t.Fatalf("Headscale revoke failed: %v", err)
	}
	// The public entry point uses the guarded client for the same local fixture.
	if _, err := Issue(context.Background(), cfg, nil); !errors.Is(err, outbound.ErrAddress) {
		t.Fatalf("public issue did not enforce outbound policy: %v", err)
	}
}

func TestHeadscaleRetainsKeyIDForMalformedExpiry(t *testing.T) {
	var revoked atomic.Bool
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "GET /api/v1/user":
			w.Write([]byte(`{"users":[{"id":"8","name":"operator"}]}`))
		case "POST /api/v1/preauthkey":
			w.Write([]byte(`{"preAuthKey":{"expiration":"malformed","id":"42","key":"synthetic-headscale-enrollment"}}`))
		case "DELETE /api/v1/preauthkey":
			revoked.Store(r.URL.Query().Get("id") == "42")
		default:
			t.Error("unexpected Headscale request")
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fixture.Close)
	cfg := Config{Kind: "headscale", ControlURL: fixture.URL, APIKey: "synthetic-headscale-bearer", User: "operator"}
	lease, err := issue(context.Background(), cfg, fixture.Client())
	if err == nil || !lease.CanRevoke() || lease.Key != "" || lease.ExpiresAt != 0 {
		t.Fatal("invalid expiry must return only the revocation metadata")
	}
	if err := revoke(context.Background(), cfg, lease, fixture.Client()); err != nil || !revoked.Load() {
		t.Fatalf("could not revoke the partially issued key: %v", err)
	}
}

func TestTailscaleUsesOAuthGrantForTaggedOneUseKeyAndRevocation(t *testing.T) {
	const clientSecret = "synthetic-client-secret"
	const oauthResult = "synthetic-access-token"
	var calls atomic.Int32
	var issued atomic.Int64
	tags := []string{"tag:server", "tag:desktop"}
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v2/oauth/token":
			if err := r.ParseForm(); err != nil ||
				r.Header.Get("Content-Type") != "application/x-www-form-urlencoded" || r.Header.Get("Authorization") != "" ||
				r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("client_id") != "fixture-client" ||
				r.Form.Get("client_secret") != clientSecret || r.Form.Get("scope") != "auth_keys" {
				t.Error("unexpected OAuth form or authentication header")
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": oauthResult, "token_type": "Bearer", "expires_in": 3600})
		case "POST /api/v2/tailnet/-/keys":
			var request struct {
				Capabilities  keyCapabilities `json:"capabilities"`
				ExpirySeconds int64           `json:"expirySeconds"`
			}
			if r.Header.Get("Authorization") != "Bearer "+oauthResult || r.Header.Get("Content-Type") != "application/json" ||
				json.NewDecoder(r.Body).Decode(&request) != nil || request.ExpirySeconds != 600 {
				t.Error("unexpected key request authorization, shape or expiry")
			}
			create := request.Capabilities.Devices.Create
			if create.Reusable || create.Ephemeral || !create.Preauthorized || !slices.Equal(create.Tags, tags) {
				t.Error("key request has incorrect capabilities")
			}
			now := time.Now().UTC().Truncate(time.Second)
			expiry := now.Add(10 * time.Minute)
			issued.Store(expiry.Unix())
			json.NewEncoder(w).Encode(map[string]any{
				"id": "kfixture", "key": "tskey-auth-synthetic-enrollment", "keyType": "auth", "created": now,
				"expires": expiry, "capabilities": request.Capabilities,
			})
		case "DELETE /api/v2/tailnet/-/keys/kfixture":
			if r.Header.Get("Authorization") != "Bearer "+oauthResult {
				t.Error("missing OAuth authentication for revocation")
			}
			w.WriteHeader(http.StatusOK)
		default:
			t.Error("unexpected Tailscale API request")
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fixture.Close)
	cfg := Config{Kind: "tailscale", ControlURL: "https://user-provided.invalid", ClientID: "fixture-client", ClientSecret: clientSecret, Tags: tags}
	client := tailscaleFixtureClient(t, fixture)
	lease, err := issue(context.Background(), cfg, client)
	if err != nil || lease.Key != "tskey-auth-synthetic-enrollment" || lease.ExpiresAt != issued.Load() || !lease.CanRevoke() {
		t.Fatalf("Tailscale issue failed or returned the wrong lease: %v", err)
	}
	if err := revoke(context.Background(), cfg, lease, client); err != nil || calls.Load() != 3 {
		t.Fatalf("Tailscale revoke failed: %v", err)
	}
}

func TestTailscalePreservesRevocationForPartialIssueAndSanitizesErrors(t *testing.T) {
	const sensitive = "synthetic-do-not-display"
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /api/v2/oauth/token":
			json.NewEncoder(w).Encode(map[string]string{"access_token": sensitive, "token_type": "Bearer"})
		case "POST /api/v2/tailnet/-/keys":
			json.NewEncoder(w).Encode(map[string]string{"id": "kpartial", "key": sensitive, "expires": sensitive})
		case "DELETE /api/v2/tailnet/-/keys/kpartial":
			http.Error(w, sensitive, http.StatusForbidden)
		default:
			t.Error("invalid provider response reached an unexpected endpoint")
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(fixture.Close)
	cfg := Config{Kind: "tailscale", ClientID: "fixture-client", ClientSecret: sensitive}
	client := tailscaleFixtureClient(t, fixture)
	lease, err := issue(context.Background(), cfg, client)
	if err == nil || !lease.CanRevoke() || lease.Key != "" || lease.ExpiresAt != 0 || strings.Contains(err.Error(), sensitive) ||
		!strings.Contains(err.Error(), "签发") {
		t.Fatal("partial issuance was lost, exposed as a usable key, or reported an unsafe diagnostic")
	}
	if err := revoke(context.Background(), cfg, lease, client); err == nil || strings.Contains(err.Error(), sensitive) ||
		!strings.Contains(err.Error(), "HTTP 403") {
		t.Fatal("revoke did not surface a sanitized stage-specific authorization error")
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func tailscaleFixtureClient(t *testing.T, fixture *httptest.Server) *http.Client {
	t.Helper()
	target, err := url.Parse(fixture.URL)
	if err != nil {
		t.Fatal(err)
	}
	client := fixture.Client()
	transport := client.Transport
	client.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "api.tailscale.com" {
			t.Error("Tailscale credentials were directed at a non-official endpoint")
			return nil, errors.New("unexpected endpoint")
		}
		local := r.Clone(r.Context())
		local.URL.Host = target.Host
		return transport.RoundTrip(local)
	})
	return client
}
