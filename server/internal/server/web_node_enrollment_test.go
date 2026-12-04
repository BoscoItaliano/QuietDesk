package server

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"quietdesk/server/internal/config"
)

func TestDockerNodeEnrollment(t *testing.T) {
	f := newFixtureWithOptions(t, false, func(_ *fixture, o *Options) { o.PublicURL = "https://fallback.example" })
	f.now.Store(time.Now().Unix())
	f.update(func(settings *config.Settings) { settings.PublicURL = "https://trusted.example:8443" })
	root := phaseBrowser(f, phaseAccount(t, f, "docker-root", "superadmin"))
	admin := phaseBrowser(f, phaseAccount(t, f, "docker-auditor", "admin"))
	anonymous := newBrowser(f)
	const relayMint = "/admin/node-enrollment/relay"
	const redeem = "/node-enrollment/redeem"
	address, pin, _ := startPlatformRelayFixture(t, f, "rdocker")
	input := url.Values{"id": {"rdocker"}, "name": {"Docker relay"}, "address": {address}}
	anonymous.post(relayMint, input, http.StatusSeeOther)
	admin.post(relayMint, input, http.StatusForbidden)
	root.post(relayMint, input, http.StatusForbidden)
	claim := func(ticket, kind, credential string, status int) {
		anonymous.post(redeem, url.Values{"ticket": {ticket}, "kind": {kind}, "credential": {credential}}, status)
	}
	ticket := func(path, page string, values url.Values) string {
		values.Set("csrf", hidden(t, root.get(page, http.StatusOK).body, "csrf"))
		reply := root.post(path, values, http.StatusOK)
		var result struct {
			Ticket, Origin string
			ExpiresAt      int64
		}
		if reply.header.Get("Cache-Control") != "no-store" || json.Unmarshal([]byte(reply.body), &result) != nil ||
			result.Ticket == "" || result.Origin != "https://trusted.example:8443" || result.ExpiresAt != f.now.Load()+900 {
			t.Fatal("mint did not bind a private short-lived ticket to the trusted origin")
		}
		return result.Ticket
	}
	expired := ticket(relayMint, "/admin/relays", input)
	f.now.Add(900)
	claim(expired, "relay", pin, http.StatusForbidden)
	failed := ticket(relayMint, "/admin/relays", input)
	claim(failed, "relay", strings.Repeat("0", 64), http.StatusBadGateway)
	if _, err := f.service.Relay.Get(t.Context(), "rdocker"); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("unhealthy node was stored")
	}
	claim(failed, "relay", pin, http.StatusForbidden)
	valid := ticket(relayMint, "/admin/relays", input)
	claim(valid, "headscale", pin, http.StatusForbidden)
	claim(valid, "relay", pin, http.StatusNoContent)
	claim(valid, "relay", pin, http.StatusForbidden)
	node, err := f.service.Relay.Get(t.Context(), "rdocker")
	if err != nil || node.State(f.clock()) != "ready" {
		t.Fatal("healthy relay was not enabled")
	}
	headscaleTicket := ticket("/admin/node-enrollment/headscale", "/admin/networks",
		url.Values{"name": {"Docker Headscale"}, "address": {"https://headscale.example"}})
	claim(headscaleTicket, "headscale", "invalid key", http.StatusBadGateway)
	claim(headscaleTicket, "headscale", "invalid key", http.StatusForbidden)
	var count int
	if err := f.db.QueryRowContext(t.Context(), "SELECT count(*) FROM audit WHERE action IN ('node.enrollment.mint','node.enrollment.redeem','node.enrollment.result') AND target='rdocker'").Scan(&count); err != nil || count != 7 {
		t.Fatal("mint, consume and outcome audit entries missing")
	}
	for _, secret := range []string{expired, failed, valid, headscaleTicket} {
		if strings.Contains(f.logs.output(), secret) {
			t.Fatal("enrollment ticket appeared in logs")
		}
	}
}
