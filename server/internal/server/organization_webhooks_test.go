package server

import (
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"quietdesk/server/internal/events"
)

func TestOrganizationWebhookManagementAndHelpdeskIdempotency(t *testing.T) {
	f := newFixture(t, false)
	_, owner := organizationFixtureAccount(t, f, "webhook-owner", "user")
	_, otherOwner := organizationFixtureAccount(t, f, "webhook-other", "user")
	org := organizationCreate(t, owner, "Webhook tenant")
	other := organizationCreate(t, otherOwner, "Other tenant")
	base := "/me/organizations/" + org
	path := base + "/webhooks"
	browser := newBrowser(f)
	browser.get(path, http.StatusSeeOther)
	browser.login("webhook-owner", syntheticPass, "")
	if body := browser.get(base+"/activity", http.StatusOK).body; !strings.Contains(body, path) {
		t.Fatal("organization activity does not link to webhook management")
	}
	browser.get("/me/organizations/"+other+"/webhooks", http.StatusNotFound)
	create := organizationForm(t, browser.get(path, http.StatusOK).body, "create")
	create.Set("endpoint", "https://127.0.0.1:8443/testing")
	create.Set("scope", events.WebhookHelpdeskScope)
	browser.post(path, url.Values{"action": {"create"}}, http.StatusForbidden)
	bad := url.Values{"action": {"create"}, "id": {create.Get("id")}, "csrf": {create.Get("csrf")},
		"endpoint": {"http://127.0.0.1"}, "scope": {events.WebhookHelpdeskScope}}
	browser.post(path, bad, http.StatusBadRequest)
	out := browser.post(path, create, http.StatusOK)
	readKey := func(body string) string {
		t.Helper()
		match := regexp.MustCompile(`readonly value="([A-Za-z0-9_-]{43})"`).FindStringSubmatch(body)
		if len(match) != 2 {
			t.Fatal("expected a one-time signing key")
		}
		return match[1]
	}
	key := readKey(out.body)
	selected := path + "?destination=" + create.Get("id")
	if out.header.Get("Cache-Control") != "no-store" || strings.Contains(browser.get(selected, http.StatusOK).body, key) {
		t.Fatal("signing key disclosure persisted")
	}
	browser.post(path, create, http.StatusConflict)
	otherBrowser := newBrowser(f)
	otherBrowser.login("webhook-other", syntheticPass, "")
	otherPath := "/me/organizations/" + other + "/webhooks"
	otherBrowser.get(otherPath+"?destination="+create.Get("id"), http.StatusNotFound)
	foreign := organizationForm(t, otherBrowser.get(otherPath, http.StatusOK).body, "create")
	foreign.Set("action", "revoke")
	foreign.Set("id", create.Get("id"))
	otherBrowser.post(otherPath, foreign, http.StatusConflict)

	ticketForm := organizationForm(t, browser.get(base+"/helpdesk", http.StatusOK).body, "create")
	ticketForm.Set("subject", "Synthetic subject must stay inside the helpdesk")
	ticketForm.Set("sla", "60")
	first := browser.post(base+"/helpdesk", ticketForm, http.StatusSeeOther)
	again := browser.post(base+"/helpdesk", ticketForm, http.StatusSeeOther)
	if first.header.Get("Location") != again.header.Get("Location") {
		t.Fatal("helpdesk mutation did not deduplicate")
	}
	var count, aid int64
	if err := f.db.QueryRow(`SELECT count(*),MAX(audit_id) FROM organization_webhook_deliveries WHERE destination=?`, create.Get("id")).Scan(&count, &aid); err != nil || count != 1 {
		t.Fatalf("expected one queued delivery for duplicate mutation: %d, %v", count, err)
	}
	body := browser.get(selected, http.StatusOK).body
	if !strings.Contains(body, "helpdesk.create") || strings.Contains(body, ticketForm.Get("subject")) ||
		!strings.Contains(body, "<td>"+strconv.FormatInt(aid, 10)+"</td>") {
		t.Fatal("delivery status did not expose only the audit reference")
	}
	rotate := organizationForm(t, body, "rotate")
	next := readKey(browser.post(path, rotate, http.StatusOK).body)
	if key == next {
		t.Fatal("rotation reused the key")
	}
	browser.post(path, rotate, http.StatusConflict)

	// The production client refuses the private receiver address.
	worker := events.NewWebhookWorker(f.db, f.ring.Clock, f.ring.Cipher)
	if worked, err := worker.Deliver(t.Context()); !worked || err != nil {
		t.Fatalf("expected a recorded failed delivery: %t, %v", worked, err)
	}
	if err := f.db.QueryRow(`SELECT count(*) FROM organization_webhook_deliveries WHERE state='pending' AND attempts=1 AND http_status=0`).Scan(&count); err != nil || count != 1 {
		t.Fatalf("private address was not blocked: %d, %v", count, err)
	}
	if _, err := f.db.Exec(`UPDATE organization_webhook_deliveries SET state='dead' WHERE destination=?`, create.Get("id")); err != nil {
		t.Fatal(err)
	}
	replay := organizationForm(t, browser.get(selected+"&state=dead", http.StatusOK).body, "replay")
	browser.post(path, replay, http.StatusSeeOther)
	browser.post(path, replay, http.StatusConflict)
	if _, err := f.db.Exec(`WITH RECURSIVE sample(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM sample WHERE n<50)
		INSERT INTO audit(at,actor_kind,actor_id,action,target,ip,detail_json,organization_id,outcome)
		SELECT ?,'account','fixture','helpdesk.create','','','{}',?,'ok' FROM sample`, f.now.Load(), org); err != nil {
		t.Fatal(err)
	}
	page := browser.get(selected, http.StatusOK).body
	cursor := regexp.MustCompile(`after=(\d+)`).FindStringSubmatch(page)
	if len(cursor) != 2 || strings.Count(page, "<td>helpdesk.create</td>") != 50 {
		t.Fatal("first page did not contain 50 deliveries and a continuation")
	}
	lastPage := browser.get(selected+"&after="+cursor[1], http.StatusOK).body
	if strings.Count(lastPage, "<td>helpdesk.create</td>") != 1 || strings.Contains(lastPage, "after=") {
		t.Fatal("continuation did not return the final delivery")
	}
	revoke := organizationForm(t, browser.get(selected, http.StatusOK).body, "revoke")
	browser.post(path, revoke, http.StatusSeeOther)
	if err := f.db.QueryRow(`SELECT count(*) FROM organization_webhook_deliveries j JOIN organization_webhooks w ON w.id=j.destination
		WHERE j.state='cancelled' AND w.signing_key IS NULL AND w.revoked_at IS NOT NULL`).Scan(&count); err != nil || count != 51 {
		t.Fatalf("revocation did not cancel queued delivery and erase signing material: %d, %v", count, err)
	}
	f.assertLogSafe(key, next)
}
