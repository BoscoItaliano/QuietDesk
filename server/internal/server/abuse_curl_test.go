package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
)

func TestAbuseCurlFixture(t *testing.T) {
	if os.Getenv("QUIETDESK_ABUSE_CURL_CHECK") != "1" {
		t.Skip("explicit curl check against the isolated account service")
	}
	f := newFixture(t, false)
	f.now.Store(time.Now().Unix())
	admin := phaseBrowser(f, phaseAccount(t, f, "curl-abuse-admin", "admin"))
	phaseAccount(t, f, "curl-ban-user", "user")
	victim := f.device()
	f.logIn(victim, "curl-ban-user")
	phaseAccount(t, f, "curl-report-viewer", "user")
	viewer := f.device()
	f.logIn(viewer, "curl-report-viewer")
	host, remote := sessionDevice(f, "curl-report-host")
	platformRelay(t, f, "rcurl")
	report := hostReport()
	report.Relay = &wire.RelayPresence{Node: "rcurl", Online: true}
	publishPresence(t, host, report)
	offer := signed[wire.SessionOffer](t, viewer, http.MethodPost, "/sessions",
		wire.CreateSessionRequest{Target: remote.Device.NID}, http.StatusOK)

	csrf := hidden(t, admin.get(abusePagePath, http.StatusOK).body, "csrf")
	post := func(form url.Values) {
		t.Helper()
		form.Set("csrf", csrf)
		request, err := http.NewRequest(http.MethodPost, f.test.URL+abusePagePath, strings.NewReader(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		for _, cookie := range admin.cookies {
			request.AddCookie(cookie)
		}
		curlFixtureRequest(t, request, http.StatusSeeOther)
		t.Logf("curl --request POST %s [action=%s] → HTTP %d", abusePagePath, form.Get("action"), http.StatusSeeOther)
	}
	post(url.Values{"action": {"ban-device"}, "id": {victim.Device.UUID}})
	fail(t, victim, http.MethodPost, "/auth/login", wire.LoginRequest{Username: "curl-ban-user",
		Password: syntheticPass, Device: victim.Device}, wire.CodeAccountDisabled)

	post(url.Values{"action": {"block-ip"}, "prefix": {"2001:db8:cafe::/48"}})
	blocked, err := f.service.Abuse.IPBlocked(t.Context(), netip.MustParseAddr("2001:db8:cafe::1"))
	if err != nil || !blocked {
		t.Fatal("curl IP block did not affect its range")
	}

	request, err := host.Request(t.Context(), http.MethodPost, wire.APIPrefix+"/reports",
		wire.ReportRequest{Session: offer.Session, Reason: "other", Note: "合成 curl 说明"})
	if err != nil {
		t.Fatal(err)
	}
	raw := curlFixtureRequest(t, request, http.StatusOK)
	t.Logf("curl --request POST %s/reports [device signed] → HTTP %d", wire.APIPrefix, http.StatusOK)
	var result wire.ReportResponse
	if json.Unmarshal(raw, &result) != nil || !wire.ValidUUID(result.ID) {
		t.Fatal("signed curl report did not return its UUID")
	}
	post(url.Values{"action": {"resolve-report"}, "id": {result.ID}, "disposition": {"handled"}})
	var status string
	if err := f.db.QueryRow("SELECT status FROM reports WHERE id=?", result.ID).Scan(&status); err != nil || status != "handled" {
		t.Fatal("curl report moderation did not update the report")
	}
	f.assertLogSafe(syntheticPass, csrf, "合成 curl 说明", offer.Session)
}

func curlFixtureRequest(t *testing.T, request *http.Request, wantStatus int) []byte {
	t.Helper()
	scratch := t.TempDir()
	header, body := filepath.Join(scratch, "headers"), filepath.Join(scratch, "body")
	var headers bytes.Buffer
	if err := request.Header.Write(&headers); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(header, headers.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(request.Body)
	_ = request.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	defer clear(data)
	if err := os.WriteFile(body, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, "curl", "-q", "--noproxy", "*", "--silent", "--show-error", "--max-time", "10",
		"--request", request.Method, "--header", "@"+header, "--data-binary", "@"+body,
		"--write-out", "\n%{http_code}", request.URL.String())
	output, err := command.Output()
	if err != nil {
		t.Fatal("isolated curl request failed", err)
	}
	newline := bytes.LastIndexByte(output, '\n')
	if newline < 0 {
		t.Fatal("curl did not report an HTTP status")
	}
	code, err := strconv.Atoi(string(output[newline+1:]))
	if err != nil || code != wantStatus {
		t.Fatalf("curl %s %s: expected HTTP %d, received %d", request.Method, request.URL.Path, wantStatus, code)
	}
	return output[:newline]
}
