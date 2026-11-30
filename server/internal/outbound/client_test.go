package outbound

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestNormalizeHTTPSRejectsAmbiguousEndpoints(t *testing.T) {
	if got, err := NormalizeHTTPS(" https://Example.COM:443/control/ "); err != nil || got != "https://example.com/control" {
		t.Fatalf("normalization = %q, %v", got, err)
	}
	for _, invalid := range []string{"http://example.com", "https://example.com:80", "https://example.com:65536",
		"https://example.com:", "https://name@example.com", "https://example.com?", "https://example.com#",
		"https://[fe80::1%25en0]:8443", "https://[example.com]:443",
	} {
		if _, err := NormalizeHTTPS(invalid); !errors.Is(err, ErrEndpoint) {
			t.Fatalf("endpoint %q was accepted: %v", invalid, err)
		}
	}
}

func TestBlockedAnswersPreventEveryDial(t *testing.T) {
	blocked := []string{"127.0.0.1", "10.2.3.4", "172.16.1.2", "192.168.3.4", "169.254.0.1", "100.64.0.7",
		"::1", "fc00::1", "fe80::1", "::ffff:10.0.0.1", "224.10.10.10", "0.0.0.0", "0.3.1.2", "::",
		"64:ff9b::a00:1", "64:ff9b:1::a00:1", "2002:a00:1::1", "::10.0.0.1"}
	for _, value := range blocked {
		lookup := func(context.Context, string, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("203.0.113.10"), netip.MustParseAddr(value)}, nil
		}
		client := newClient(nil, lookup, func(context.Context, string, string) (net.Conn, error) {
			t.Errorf("dial called with a prohibited mixed DNS answer: %s", value)
			return nil, errors.New("unexpected dial")
		}, time.Second)
		_, err := client.Get("https://example.com")
		if !errors.Is(err, ErrAddress) {
			t.Fatalf("DNS answer %s got %v", value, err)
		}
	}
}

func TestDialUsesOnlyTheValidatedAddressAndVerifiesOriginalName(t *testing.T) {
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != "example.com" {
			t.Errorf("TLS name = %q", r.TLS.ServerName)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(fixture.Close)
	var calls, dials atomic.Int32
	lookup := func(context.Context, string, string) ([]netip.Addr, error) {
		if calls.Add(1) == 2 {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("203.0.113.10")}, nil
	}
	client := newClient(nil, lookup, func(ctx context.Context, network, addr string) (net.Conn, error) {
		dials.Add(1)
		if addr != "203.0.113.10:443" {
			t.Errorf("expected fixed numeric address, got %s", addr)
		}
		return (&net.Dialer{}).DialContext(ctx, network, fixture.Listener.Addr().String())
	}, time.Second)
	useFixtureRoots(client, fixture)
	res, err := client.Get("https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNoContent || dials.Load() != 1 || calls.Load() != 1 {
		t.Fatal("expected one lookup, one fixed dial and a verified HTTPS response")
	}
	if _, err := client.Get("https://example.com"); !errors.Is(err, ErrAddress) || dials.Load() != 1 {
		t.Fatalf("rebound DNS answer was not blocked: %v", err)
	}
	if res, err := client.Get("https://wrong.invalid"); err == nil {
		res.Body.Close()
		t.Fatal("HTTPS accepted a certificate for another name")
	}
}

func TestAdminAllowlistAllowsLoopbackAndKeepsRedirectsAndProxiesOff(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	var requests atomic.Int32
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Redirect(w, r, "https://127.0.0.1:9/elsewhere", http.StatusFound)
	}))
	t.Cleanup(fixture.Close)
	allowed, err := ParseAllowlist([]string{"127.0.0.1", "10.0.0.2/8"})
	if err != nil || allowed[0].String() != "127.0.0.1/32" || allowed[1].String() != "10.0.0.0/8" {
		t.Fatalf("allowlist = %v, %v", allowed, err)
	}
	blocked := NewClient(nil)
	if _, err := blocked.Get(fixture.URL); !errors.Is(err, ErrAddress) {
		t.Fatalf("loopback without allowlist = %v", err)
	}
	client := NewClient(allowed)
	useFixtureRoots(client, fixture)
	res, err := client.Get(fixture.URL)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusFound || requests.Load() != 1 {
		t.Fatalf("unexpected redirect behavior: HTTP %d, requests %d", res.StatusCode, requests.Load())
	}
	if _, err := client.Get(strings.Replace(fixture.URL, "https://", "http://", 1)); !errors.Is(err, ErrEndpoint) {
		t.Fatalf("plain HTTP = %v", err)
	}
}

func TestBodyBudgetBoundsStreamingAndStalledReads(t *testing.T) {
	fixture := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/length" {
			w.Header().Set("Content-Length", fmt.Sprint(MaxResponseBytes+1))
		}
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		if r.URL.Path == "/wait" {
			<-r.Context().Done()
			return
		}
		io.WriteString(w, strings.Repeat("x", MaxResponseBytes+1))
	}))
	t.Cleanup(fixture.Close)
	allowed, _ := ParseAllowlist([]string{"127.0.0.1"})
	client := newClient(allowed, net.DefaultResolver.LookupNetIP, (&net.Dialer{}).DialContext, 250*time.Millisecond)
	useFixtureRoots(client, fixture)
	if _, err := client.Get(fixture.URL + "/length"); !errors.Is(err, ErrResponseLimit) {
		t.Fatalf("oversized length = %v", err)
	}
	res, err := client.Get(fixture.URL + "/chunked")
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(res.Body)
	res.Body.Close()
	if len(body) != MaxResponseBytes || !errors.Is(err, ErrResponseLimit) {
		t.Fatalf("oversized streaming response got %d bytes, %v", len(body), err)
	}
	res, err = client.Get(fixture.URL + "/wait")
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.ReadAll(res.Body)
	res.Body.Close()
	var timeoutErr net.Error
	if !errors.As(err, &timeoutErr) || !timeoutErr.Timeout() {
		t.Fatalf("stalled response = %v", err)
	}
}

func TestConnectBudgetIncludesDNS(t *testing.T) {
	client := newClient(nil, func(ctx context.Context, _, _ string) ([]netip.Addr, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}, nil, 50*time.Millisecond)
	if _, err := client.Get("https://example.com"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("DNS timeout = %v", err)
	}
}

func useFixtureRoots(client *http.Client, fixture *httptest.Server) {
	client.Transport.(guardedTransport).base.TLSClientConfig = fixture.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
}
