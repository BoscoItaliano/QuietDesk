package server

import (
	"crypto/sha256"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/retention"
)

func TestClientIncidentsCountWithoutIdentities(t *testing.T) {
	f := newFixture(t, false)
	owner := f.create("diagnostic-owner")
	c := f.device()
	c.Device.Platform = "windows"
	f.logIn(c, owner.Username)
	event := wire.ClientIncident{Arch: "arm64", Version: "0.7.108", Build: 44, Role: "host", Stage: "input", Kind: "panic", Reason: "unknown", Site: 23}
	const path = wire.ClientIncidentPath
	for _, bad := range []any{
		struct {
			wire.ClientIncident
			Message string `json:"message"`
		}{event, "never-store-incident-message"},
		struct {
			wire.ClientIncident
			Address string `json:"address"`
		}{event, "10.0.0.1"},
		wire.ClientIncident{Kind: "unfiltered"},
	} {
		signed[wire.ErrorResponse](t, c, http.MethodPost, path, bad, http.StatusBadRequest)
	}
	for range 12 {
		if !signed[wire.OKResponse](t, c, http.MethodPost, path, event, http.StatusOK).OK {
			t.Fatal("missing receipt")
		}
	}
	signed[wire.ErrorResponse](t, c, http.MethodPost, path, event, http.StatusTooManyRequests)
	const testToken = "synthetic-diagnostic-operator"
	digest := sha256.Sum256([]byte(testToken))
	f.service.options.MetricsTokenDigest = digest[:]
	f.service.options.Proxy.Enabled = true
	mux := http.NewServeMux()
	f.service.mountMetrics(mux)
	summary := func(token string, want int) []incidentCount {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/metrics/client-incidents", nil)
		req.RemoteAddr = "127.0.0.1:5440"
		req.Header.Set("X-Forwarded-For", "127.0.0.1")
		req.Header.Set("Authorization", "Bearer "+token)
		result := httptest.NewRecorder()
		mux.ServeHTTP(result, req)
		if result.Code != want || result.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("operator status %d", result.Code)
		}
		if want != http.StatusOK {
			return nil
		}
		for _, raw := range []string{owner.ID, c.Device.UUID, owner.Username, "never-store-incident-message", "127.0.0.1", testToken} {
			if strings.Contains(result.Body.String(), raw) {
				t.Fatal("unexpected personal data")
			}
		}
		var counts []incidentCount
		if err := json.Unmarshal(result.Body.Bytes(), &counts); err != nil {
			t.Fatal(err)
		}
		return counts
	}
	summary("", http.StatusForbidden)
	if counts := summary(testToken, http.StatusOK); len(counts) != 1 || counts[0].Count != 12 || counts[0].Platform != "windows" || counts[0].ClientIncident != event {
		t.Fatalf("counts %+v", counts)
	}
	if strings.Contains(f.logs.output(), "never-store-incident-message") {
		t.Fatal("rejected fields logged")
	}
	f.now.Add(int64(14 * 24 * time.Hour / time.Second))
	if len(summary(testToken, http.StatusOK)) != 0 {
		t.Fatal("expired counts visible")
	}
	if err := retention.Sweep(t.Context(), f.db, f.clock()); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := f.db.QueryRow("SELECT count(*) FROM client_incident_counts").Scan(&n); err != nil || n != 0 {
		t.Fatal("expired counts retained", err)
	}
}

func TestClientIncidentBucketCap(t *testing.T) {
	f := newFixture(t, false)
	c := f.device()
	c.Device.Platform = "windows"
	f.logIn(c, f.create("incident-cap").Username)
	_, err := f.db.Exec(`WITH RECURSIVE sites(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM sites WHERE i<?)
        INSERT INTO client_incident_counts SELECT ?,'windows','1.0.0',0,'x64','host','input','panic','unknown',i,1 FROM sites`, maxDailyIncidentBuckets, f.now.Load()/86400)
	if err != nil {
		t.Fatal(err)
	}
	event := wire.ClientIncident{Version: "1.0.0", Arch: "x64", Role: "host", Stage: "input", Kind: "panic", Reason: "unknown", Site: 1}
	signed[wire.OKResponse](t, c, http.MethodPost, wire.ClientIncidentPath, event, http.StatusOK)
	event.Site = maxDailyIncidentBuckets + 1
	signed[wire.ErrorResponse](t, c, http.MethodPost, wire.ClientIncidentPath, event, http.StatusTooManyRequests)
}
