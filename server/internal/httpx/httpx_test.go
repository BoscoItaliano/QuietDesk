package httpx

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"quietdesk/account/wire"
)

func TestProxyUsesOnlyTheTrustedNearestHop(t *testing.T) {
	request := httptest.NewRequest(http.MethodGet, "/", nil)
	request.Header.Add("X-Forwarded-For", "198.51.100.30, 198.51.100.31")
	request.RemoteAddr = "192.168.1.2:24100"
	proxy := ProxyPolicy{Enabled: true, Trusted: []netip.Prefix{netip.MustParsePrefix("192.168.1.2/32")}}
	if ip := proxy.SourceIP(request).String(); ip != "198.51.100.31" {
		t.Fatalf("trusted reverse proxy gave %s", ip)
	}
	request.RemoteAddr = "192.168.1.3:24100"
	if ip := proxy.SourceIP(request).String(); ip != "192.168.1.3" {
		t.Fatalf("accepted forged forwarding header: %s", ip)
	}
}

func TestBodyLimitAndRecoveryDoNotExposeRequestSecrets(t *testing.T) {
	var logs bytes.Buffer
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/test/{token}", func(w http.ResponseWriter, r *http.Request) {
		if _, err := ReadBody(r); err != nil {
			Error(w, wire.CodeBadRequest, "请求不合法")
			return
		}
		panic("synthetic-secret-panic")
	})
	handler := Handler(mux, ProxyPolicy{}, slog.New(slog.NewTextHandler(&logs, nil)))
	const path = "/api/v1/test/synthetic-secret-token?value=synthetic-secret-query"
	request := httptest.NewRequest(http.MethodPost, path, strings.NewReader("synthetic-secret-body"+strings.Repeat("x", wire.MaxAPIBodyBytes)))
	request.Header.Set("Content-Type", "application/json")
	request.ContentLength = -1
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("oversized upload status = %d", response.Code)
	}
	request = httptest.NewRequest(http.MethodPost, path, strings.NewReader("{}"))
	request.Header.Set("Content-Type", "application/json")
	response = httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable || !strings.Contains(response.Body.String(), string(wire.CodeUnavailable)) {
		t.Fatalf("panic did not produce a generic API error: %d", response.Code)
	}
	if strings.Contains(logs.String(), "synthetic-secret-") || strings.Contains(response.Body.String(), "synthetic-secret-") {
		t.Fatal("recovery or access logs contain sensitive request content")
	}
}
