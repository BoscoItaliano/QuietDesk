package server

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/browserhost"
)

func TestBrowserHostAccountScopeAndTicket(t *testing.T) {
	f := newFixture(t, false)
	owner, stranger := f.create("browser-owner"), f.create("browser-other")
	device, otherDevice := f.device(), f.device()
	f.logIn(device, owner.Username)
	f.logIn(otherDevice, stranger.Username)
	browser, other := newBrowser(f), newBrowser(f)
	browser.login(owner.Username, syntheticPass, "")
	other.login(stranger.Username, syntheticPass, "")
	const origin = "https://controller.example.test"
	open := func(route string) wire.BrowserHostRequest {
		signed[wire.BrowserHostReply](t, device, "POST", wire.BrowserHostPath, wire.BrowserHostRequest{
			Route: route, Open: &wire.BrowserHostRegistration{Origin: origin, Fingerprint: strings.Repeat("a", 64), Expires: f.clock().Unix() + 20},
		}, 200)
		return wire.BrowserHostRequest{Route: route}
	}
	grant := func(client *browserFixture, route, action string, status int) string {
		page := client.get("/me/browser", 200)
		reply := client.post("/me/browser", url.Values{"csrf": {hidden(t, page.body, "csrf")}, "route": {route}, "action": {action}}, status)
		if status != 200 {
			return ""
		}
		const marker = `<input id="browser-account-ticket" readonly value="`
		_, after, ok := strings.Cut(reply.body, marker)
		if !ok {
			t.Fatal("account did not issue a browser ticket")
		}
		token, _, _ := strings.Cut(after, `"`)
		return token
	}
	exchange := func(req browserhost.BrowserRequest, origin string, status int) http.Header {
		body, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		r, err := http.NewRequestWithContext(t.Context(), "POST", f.test.URL+wire.BrowserSignalPrefix, bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Origin", origin)
		r.Header.Set("Content-Type", "text/plain")
		response, err := f.test.Client().Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != status {
			t.Fatalf("signal status %d, expected %d", response.StatusCode, status)
		}
		return response.Header
	}

	host := open(strings.Repeat("B", 26))
	if strings.Contains(other.get("/me/browser", 200).body, host.Route) {
		t.Fatal("cross-account directory disclosed the host")
	}
	grant(other, host.Route, "grant", wire.CodeExpired.HTTPStatus())
	fail(t, otherDevice, "POST", wire.BrowserHostPath, host, wire.CodeExpired)
	grant(browser, host.Route, "", http.StatusBadRequest)
	token := grant(browser, host.Route, "grant", 200)
	grant(browser, host.Route, "grant", http.StatusConflict)
	offer := &wire.BrowserOffer{SDP: "test payload", MAC: strings.Repeat("x", 43)}
	request := browserhost.BrowserRequest{Route: host.Route, Token: token, Offer: offer}
	if exchange(request, "https://different.example.test", wire.CodeExpired.HTTPStatus()).Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("foreign origin received CORS permission")
	}
	if exchange(request, origin, http.StatusNoContent).Get("Access-Control-Allow-Origin") != origin {
		t.Fatal("bound origin did not receive CORS permission")
	}
	exchange(request, origin, http.StatusConflict)
	first := signed[wire.BrowserHostReply](t, device, "POST", wire.BrowserHostPath, host, 200)
	second := signed[wire.BrowserHostReply](t, device, "POST", wire.BrowserHostPath, host, 200)
	if first.Offer == nil || *first.Offer != *offer || second.Offer != nil {
		t.Fatal("native host must consume the offer exactly once")
	}

	answer := wire.BrowserHostRequest{Route: host.Route,
		Answer: &wire.BrowserAnswer{Statement: "synthetic-answer", Signature: strings.Repeat("y", 86)}}
	signed[wire.BrowserHostReply](t, device, "POST", wire.BrowserHostPath, answer, 200)
	request.Offer = nil
	exchange(request, origin, 200)
	exchange(request, origin, 409)

	logout := hidden(t, browser.get("/me/browser", 200).body, "csrf")
	browser.post("/logout", url.Values{"csrf": {logout}}, http.StatusSeeOther)
	fail(t, device, "POST", wire.BrowserHostPath, host, wire.CodeExpired)
	exchange(request, origin, wire.CodeExpired.HTTPStatus())

	browser.login(owner.Username, syntheticPass, "")
	host = open(strings.Repeat("C", 26))
	token = grant(browser, host.Route, "grant", 200)
	grant(browser, host.Route, "revoke", http.StatusSeeOther)
	exchange(browserhost.BrowserRequest{Route: host.Route, Token: token}, origin, wire.CodeExpired.HTTPStatus())

	host = open(strings.Repeat("D", 26))
	token = grant(browser, host.Route, "grant", 200)
	// Keep the host lease current so expiry is attributable to the invitation.
	f.now.Add(11)
	signed[wire.BrowserHostReply](t, device, "POST", wire.BrowserHostPath, host, 200)
	f.now.Add(10)
	fail(t, device, "POST", wire.BrowserHostPath, host, wire.CodeExpired)
	exchange(browserhost.BrowserRequest{Route: host.Route, Token: token}, origin, wire.CodeExpired.HTTPStatus())
	f.assertLogSafe(token, offer.SDP, offer.MAC)

	host = open(strings.Repeat("E", 26))
	token = grant(browser, host.Route, "grant", http.StatusOK)
	f.logIn(device, stranger.Username)
	exchange(browserhost.BrowserRequest{Route: host.Route, Token: token}, origin, wire.CodeExpired.HTTPStatus())
	if strings.Contains(other.get("/me/browser", http.StatusOK).body, host.Route) {
		t.Fatal("a device changing account carried its old browser route to the new owner")
	}
	fail(t, device, "POST", wire.BrowserHostPath, host, wire.CodeExpired)
}

func TestBrowserHostNativeFlow(t *testing.T) {
	root := os.Getenv("RWP60_CHECK_ROOT")
	if root == "" {
		t.Skip("run scripts/run-browser-host-checks.sh to build the native and browser fixtures")
	}
	f := newFixture(t, false)
	f.now.Store(0)
	owner := f.create("browser-native")
	account := httptest.NewTLSServer(f.test.Config.Handler)
	defer account.Close()
	script, err := filepath.Abs("../../../scripts/browser-account-checks.cjs")
	if err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), "node", script, root)
	command.Env = append(os.Environ(), "RWP60_ACCOUNT_URL="+account.URL,
		fmt.Sprintf("RWP61_ACCOUNT_CERT=%x", sha256.Sum256(account.Certificate().Raw)),
		"RWP60_ACCOUNT_USER="+owner.Username, "RWP60_ACCOUNT_PASSWORD="+syntheticPass)
	command.Stdout, command.Stderr = os.Stdout, os.Stderr
	if err := command.Run(); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserHostSignalOverloadRecovers(t *testing.T) {
	f := newFixture(t, false)
	request := func(body string) int {
		t.Helper()
		response, err := f.test.Client().Post(f.test.URL+wire.BrowserSignalPrefix, "text/plain", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		return response.StatusCode
	}
	if status := request(strings.Repeat("x", wire.MaxAPIBodyBytes+1)); status != http.StatusBadRequest {
		t.Fatalf("oversize signal returned %d", status)
	}
	var overloaded bool
	for range 300 {
		if request("{}") == http.StatusTooManyRequests {
			overloaded = true
			break
		}
	}
	if !overloaded {
		t.Fatal("browser ingress admitted an unbounded burst")
	}
	response, err := f.test.Client().Get(f.test.URL + wire.APIPrefix + "/server/info")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatal("the signaling bucket impaired native API discovery")
	}
	f.now.Add(60)
	if status := request("{}"); status != http.StatusBadRequest {
		t.Fatalf("signaling did not recover after overload: %d", status)
	}
}
