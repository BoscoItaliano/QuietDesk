package server

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/sessions"
)

func TestHelpdeskAssignmentAndAssistLifecycle(t *testing.T) {
	f := newAssistFixture(t)
	f.now.Store(time.Now().Unix())
	platformRelay(t, f, "r1")
	requester, owner := organizationFixtureAccount(t, f, "desk-owner", "user")
	first, firstDevice := organizationFixtureAccount(t, f, "desk-first", "user")
	second, secondDevice := organizationFixtureAccount(t, f, "desk-second", "user")
	outsider, outsideDevice := organizationFixtureAccount(t, f, "desk-elsewhere", "admin")
	org := organizationCreate(t, owner, "Support organization")
	other := organizationCreate(t, outsideDevice, "Other organization")
	firstCode, _ := organizationInvite(t, owner, org)
	organizationWrite(t, firstDevice, organizationAccept(t, firstCode))
	secondCode, _ := organizationInvite(t, owner, org)
	organizationWrite(t, secondDevice, organizationAccept(t, secondCode))
	idempotency := func() string {
		t.Helper()
		id, err := auth.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	s := f.service.Sessions
	change := func(account string, req sessions.DeskChange) string {
		t.Helper()
		if req.Mutation == "" {
			req.Mutation = idempotency()
		}
		id, err := s.ChangeDesk(t.Context(), auth.Actor{AccountID: account}, org, req)
		if err != nil {
			t.Fatalf("%s: %v", req.Action, err)
		}
		return id
	}
	ticket := change(requester.ID, sessions.DeskChange{Action: "create", Subject: "Synthetic support", SLAMinutes: 1})
	guest, invite := assistGuestToken(t), assistInvitation(t)
	guestAssist(t, f, guest, invite, http.StatusOK)
	link := sessions.DeskChange{Action: "link", ID: ticket, Revision: 1, Code: invite.Code, Mutation: idempotency()}
	change(requester.ID, link)
	change(requester.ID, link)
	fail(t, firstDevice, http.MethodPost, wire.AssistDevicePath, wire.AssistRequest{Action: wire.AssistClaim, Code: invite.Code}, wire.CodeNotFound)
	fail(t, firstDevice, http.MethodPost, wire.AssistDevicePath, wire.AssistRequest{Action: wire.AssistClaim, Code: ticket}, wire.CodeBadRequest)
	type claimResult struct {
		account string
		err     error
		req     sessions.DeskChange
	}
	results := make(chan claimResult, 2)
	for _, account := range []string{first.ID, second.ID} {
		req := sessions.DeskChange{Action: "claim", ID: ticket, Revision: 2, Mutation: idempotency()}
		go func() {
			_, err := s.ChangeDesk(t.Context(), auth.Actor{AccountID: account}, org, req)
			results <- claimResult{account, err, req}
		}()
	}
	winner, loser := <-results, <-results
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if winner.err != nil || loser.err == nil {
		t.Fatalf("claim results: %v, %v", winner.err, loser.err)
	}
	change(winner.account, winner.req)
	oldDevice, newDevice, newUsername := firstDevice, secondDevice, second.Username
	if winner.account == second.ID {
		oldDevice, newDevice, newUsername = secondDevice, firstDevice, first.Username
	}
	for _, tenant := range []string{org, other} {
		if _, err := s.ReadDesk(t.Context(), tenant, outsider.ID, ticket, "", 0, 0); err == nil {
			t.Fatal("tenant admin saw another organization's ticket")
		}
	}
	if _, err := s.ReadDesk(t.Context(), org, loser.account, ticket, "", 0, 0); err == nil {
		t.Fatal("unassigned member saw claimed ticket")
	}
	if _, err := s.ChangeDesk(t.Context(), auth.Actor{AccountID: requester.ID}, org,
		sessions.DeskChange{Action: "transfer", ID: ticket, Revision: 3, Technician: outsider.Username, Mutation: idempotency()}); err == nil {
		t.Fatal("cross-tenant technician assigned")
	}
	claim := wire.AssistRequest{Action: wire.AssistClaim, Code: invite.Code}
	fail(t, outsideDevice, http.MethodPost, wire.AssistDevicePath, claim, wire.CodeNotFound)
	fail(t, newDevice, http.MethodPost, wire.AssistDevicePath, claim, wire.CodeNotFound)
	if state := signed[wire.AssistStatusResponse](t, oldDevice, http.MethodPost, wire.AssistDevicePath, claim, http.StatusOK); state.State != wire.AssistConfirmation || state.Handoff != nil {
		t.Fatalf("claim bypassed onsite confirmation: %+v", state)
	}
	guestAction := func(token, id string, action wire.AssistAction, decision wire.AssistDecision) wire.AssistStatusResponse {
		t.Helper()
		return guestAssist(t, f, token, wire.AssistRequest{Invite: id, Action: action, Decision: decision}, http.StatusOK)
	}
	if state := guestAction(guest, invite.Invite, wire.AssistDecide, wire.AssistView); state.State != wire.AssistApproved {
		t.Fatalf("initial onsite confirmation: %+v", state)
	}
	handoff := wire.AssistRequest{Action: wire.AssistHandoff, Invite: invite.Invite}
	old := signed[wire.AssistStatusResponse](t, oldDevice, http.MethodPost, wire.AssistDevicePath, handoff, http.StatusOK)
	if old.Handoff == nil {
		t.Fatal("approved invite did not yield a route")
	}
	guestAction(guest, invite.Invite, wire.AssistConnected, "")
	f.now.Add(9)
	transfer := sessions.DeskChange{Action: "transfer", ID: ticket, Revision: 3, Technician: newUsername, Mutation: idempotency()}
	change(winner.account, transfer)
	change(winner.account, transfer)
	state := signed[wire.AssistStatusResponse](t, oldDevice, http.MethodPost, wire.AssistDevicePath, handoff, http.StatusOK)
	if state.State != wire.AssistRevoked || state.Lease != 0 || state.Handoff != nil || state.Reason != "helpdesk_transferred" {
		t.Fatalf("former technician retained authorization: %+v", state)
	}
	revoked := guestAction(guest, invite.Invite, wire.AssistDecide, wire.AssistView)
	if revoked.State != wire.AssistRevoked || revoked.Reason != "helpdesk_transferred" || revoked.Lease != 0 {
		t.Fatalf("guest was not notified or stale approval was accepted: %+v", revoked)
	}
	fail(t, newDevice, http.MethodPost, wire.AssistDevicePath, claim, wire.CodeNotFound)
	newGuest, newInvite := assistGuestToken(t), assistInvitation(t)
	guestAssist(t, f, newGuest, newInvite, http.StatusOK)
	change(requester.ID, sessions.DeskChange{Action: "link", ID: ticket, Revision: 4, Code: newInvite.Code})
	freshClaim := wire.AssistRequest{Action: wire.AssistClaim, Code: newInvite.Code}
	fail(t, oldDevice, http.MethodPost, wire.AssistDevicePath, freshClaim, wire.CodeNotFound)
	if state := signed[wire.AssistStatusResponse](t, newDevice, http.MethodPost, wire.AssistDevicePath, freshClaim, http.StatusOK); state.State != wire.AssistConfirmation || state.Lease != 0 {
		t.Fatalf("replacement reused approval: %+v", state)
	}
	guestAction(newGuest, newInvite.Invite, wire.AssistDecide, wire.AssistView)
	fresh := signed[wire.AssistStatusResponse](t, newDevice, http.MethodPost, wire.AssistDevicePath,
		wire.AssistRequest{Action: wire.AssistHandoff, Invite: newInvite.Invite}, http.StatusOK)
	if fresh.Handoff == nil || fresh.Handoff.Session == old.Handoff.Session || fresh.Handoff.Password == old.Handoff.Password {
		t.Fatal("replacement route did not rotate session and password")
	}
	f.now.Add(61)
	change(requester.ID, sessions.DeskChange{Action: "cancel", ID: ticket, Revision: 5})
	if state := guestAction(newGuest, newInvite.Invite, wire.AssistHandoff, ""); state.State != wire.AssistRevoked || state.Handoff != nil {
		t.Fatalf("cancel failed to revoke issued handoff: %+v", state)
	}
	page, err := s.ReadDesk(t.Context(), org, requester.ID, ticket, "", 0, 0)
	if err != nil || len(page.Rows) != 1 || !page.Rows[0].Overdue || page.Rows[0].ServiceSeconds != 9 || len(page.Attempts) != 2 ||
		page.Attempts[1].Session != old.Handoff.Session || page.Attempts[0].Session != fresh.Handoff.Session {
		t.Fatalf("incorrect report or session history: %+v, %v", page, err)
	}
	for _, action := range []string{"helpdesk.claim", "helpdesk.transfer", "helpdesk.cancel"} {
		var count int
		if err := f.db.QueryRow(`SELECT count(*) FROM audit WHERE organization_id=? AND organization_resource=? AND action=?`, org, ticket, action).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s audit: %d, %v", action, count, err)
		}
	}
	var handoffs int
	if err := f.db.QueryRow(`SELECT count(*) FROM assist_sessions WHERE handoff IS NOT NULL`).Scan(&handoffs); err != nil || handoffs != 0 {
		t.Fatalf("handoffs retained: %d, %v", handoffs, err)
	}
	f.assertLogSafe(invite.Code, newInvite.Code, guest, newGuest, old.Handoff.Password, fresh.Handoff.Password)
}

func TestHelpdeskWebQueue(t *testing.T) {
	f := newFixture(t, false)
	f.now.Store(time.Date(2026, 12, 3, 1, 30, 0, 0, time.UTC).Unix())
	_, owner := organizationFixtureAccount(t, f, "desk-web-owner", "user")
	org := organizationCreate(t, owner, "Desk web")
	browser := newBrowser(f)
	orgURL := "/me/organizations/" + org
	base := orgURL + "/helpdesk"
	browser.get(base, http.StatusSeeOther)
	browser.login("desk-web-owner", syntheticPass, "")
	if body := browser.get(orgURL, http.StatusOK).body; !strings.Contains(body, base) {
		t.Fatal("organization renders without helpdesk link")
	}
	create := organizationForm(t, browser.get(base, http.StatusOK).body, "create")
	create.Set("subject", "Timezone fixture")
	create.Set("sla", "60")
	browser.post(base, url.Values{"action": {"create"}}, http.StatusForbidden)
	ticket := browser.post(base, create, http.StatusSeeOther).header.Get("Location")
	if retry := browser.post(base, create, http.StatusSeeOther).header.Get("Location"); retry != ticket {
		t.Fatal("web create retry returned another ticket")
	}
	for _, sample := range []struct {
		date    string
		visible bool
	}{{"2026-12-02", true}, {"2026-12-03", false}} {
		body := browser.get(base+"?tz=America%2FLos_Angeles&date="+sample.date, http.StatusOK).body
		if strings.Contains(body, "Timezone fixture") != sample.visible {
			t.Fatal("date filter used UTC rather than selected local date")
		}
	}
	body := browser.get(ticket, http.StatusOK).body
	browser.post(ticket, organizationForm(t, body, "close"), http.StatusSeeOther)
	rate := organizationForm(t, browser.get(ticket, http.StatusOK).body, "rate")
	rate.Set("rating", "5")
	browser.post(ticket, rate, http.StatusSeeOther)
	body = browser.get(ticket, http.StatusOK).body
	if !strings.Contains(body, "5 / 5") || !strings.Contains(body, "已关闭") {
		t.Fatal("closed ticket does not show its rating")
	}
	f.now.Add(7200)
	browser.post(ticket, organizationForm(t, body, "reopen"), http.StatusSeeOther)
	body = browser.get(ticket, http.StatusOK).body
	if strings.Contains(body, "5 / 5") || strings.Contains(body, "已逾期") || !strings.Contains(body, `value="claim"`) {
		t.Fatal("reopen did not reset the assignment, rating, and deadline")
	}
}
