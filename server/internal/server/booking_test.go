package server

import (
	"html"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/sessions"
)

func TestBookingCapacityIsolationAndDST(t *testing.T) {
	f := newFixture(t, false)
	f.now.Store(time.Date(2026, 11, 1, 5, 0, 0, 0, time.UTC).Unix())
	owner, device := organizationFixtureAccount(t, f, "booking-owner", "user")
	outside, outDevice := organizationFixtureAccount(t, f, "booking-outsider", "user")
	org := organizationCreate(t, device, "Booking fixture")
	other := organizationCreate(t, outDevice, "Other fixture")
	machine := organizationBind(t, f, device)
	organizationWrite(t, device, organizationCommand(t, "assign-machine", org, machine))
	actor := auth.Actor{AccountID: owner.ID}
	change := func(org string, actor auth.Actor, req sessions.BookingChange) (string, error) {
		return f.service.Sessions.ChangeBooking(t.Context(), actor, org, req)
	}
	save := func(req sessions.BookingChange) string {
		t.Helper()
		if req.Mutation == "" {
			req.Mutation = organizationCommand(t, "", "", "").MutationID
		}
		id, err := change(org, actor, req)
		if err != nil {
			t.Fatalf("%s: %v", req.Action, err)
		}
		return id
	}
	ticket := func(subject string) string {
		t.Helper()
		id, err := f.service.Sessions.ChangeDesk(t.Context(), actor, org, sessions.DeskChange{
			Action: "create", Mutation: organizationCommand(t, "", "", "").MutationID, Subject: subject, SLAMinutes: 15})
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	browser := newBrowser(f)
	browser.login(owner.Username, syntheticPass, "")
	base := "/me/organizations/" + org + "/booking?tz=America%2FNew_York&date=2026-11-01"
	form := organizationForm(t, browser.get(base, http.StatusOK).body, "add-shift")
	form.Set("machine", machine)
	form.Set("zone", "America/New_York")
	form.Set("start", "2026-11-01T01:00:00-04:00")
	form.Set("end", "2026-11-01T01:00:00-05:00")
	form.Set("capacity", "1")
	dstInvalid := organizationForm(t, browser.get(base, http.StatusOK).body, "add-shift")
	for k, v := range form {
		if k != "mutation" {
			dstInvalid[k] = v
		}
	}
	dstInvalid.Set("start", "2026-03-08T02:15:00-05:00")
	dstInvalid.Set("end", "2026-03-08T04:00:00-04:00")
	browser.post(base, dstInvalid, http.StatusBadRequest)
	location := browser.post(base, form, http.StatusSeeOther).header.Get("Location")
	if again := browser.post(base, form, http.StatusSeeOther).header.Get("Location"); again != location {
		t.Fatal("shift retry returned a different shift")
	}
	_, shift, _ := strings.Cut(location, "#")
	body := browser.get(base, http.StatusOK).body
	if !strings.Contains(body, "01:00:00 -04:00") || !strings.Contains(body, "01:00:00 -05:00") {
		t.Fatal("the two occurrences of 01:00 were not distinguished")
	}
	utc := browser.get("/me/organizations/"+org+"/booking?tz=UTC&date=2026-11-01", http.StatusOK).body
	utc = html.UnescapeString(utc)
	if !strings.Contains(utc, "05:00:00 +00:00") || !strings.Contains(utc, "06:00:00 +00:00") {
		t.Fatal("UTC view does not show the same instants")
	}
	edit := organizationForm(t, body, "edit-shift")
	edit.Set("zone", "America/New_York")
	edit.Set("start", form.Get("start"))
	edit.Set("end", form.Get("end"))
	edit.Set("capacity", "1")
	browser.post(base, edit, http.StatusSeeOther)

	common := sessions.BookingChange{Action: "book", Shift: shift, Zone: form.Get("zone"), Start: form.Get("start"), End: form.Get("end")}
	type result struct {
		id  string
		req sessions.BookingChange
		err error
	}
	results := make(chan result, 2)
	for _, subject := range []string{"First request", "Second request"} {
		req := common
		req.Ticket = ticket(subject)
		req.Mutation = organizationCommand(t, "", "", "").MutationID
		go func() {
			id, err := change(org, actor, req)
			results <- result{id, req, err}
		}()
	}
	winner, loser := <-results, <-results
	if winner.err != nil {
		winner, loser = loser, winner
	}
	if winner.err != nil || loser.err == nil {
		t.Fatalf("capacity 1: winner %v, loser %v", winner.err, loser.err)
	}
	if failure, ok := loser.err.(auth.Failure); !ok || failure.Response.Error.Code != wire.CodeOrganizationConflict {
		t.Fatalf("loser did not get a capacity conflict: %v", loser.err)
	}
	if id := save(winner.req); id != winner.id {
		t.Fatal("booking retry changed the receipt")
	}

	outsider := auth.Actor{AccountID: outside.ID}
	outBrowser := newBrowser(f)
	outBrowser.login(outside.Username, syntheticPass, "")
	outBrowser.get(base, http.StatusNotFound)
	if _, err := change(other, outsider, winner.req); err == nil {
		t.Fatal("foreign shift and ticket accepted")
	}
	later := save(sessions.BookingChange{Action: "add-shift", Machine: machine, Zone: common.Zone,
		Start: "2026-11-01T01:00:00-05:00", End: "2026-11-01T02:00:00-05:00", Capacity: 1})
	move := sessions.BookingChange{Action: "reschedule", ID: winner.id, Revision: 1,
		Mutation: organizationCommand(t, "", "", "").MutationID, Shift: later, Zone: common.Zone,
		Start: "2026-11-01T01:00:00-05:00", End: "2026-11-01T02:00:00-05:00"}
	moved := save(move)
	if save(move) != moved || moved == winner.id {
		t.Fatal("reschedule retry did not return the same replacement")
	}
	replacement := save(loser.req)
	save(sessions.BookingChange{Action: "claim-seat", ID: replacement, Revision: 1})
	cancel := sessions.BookingChange{Action: "cancel-booking", ID: moved, Revision: 1, Mutation: organizationCommand(t, "", "", "").MutationID}
	if save(cancel) != save(cancel) {
		t.Fatal("cancellation receipt changed")
	}
	f.now.Add(3600)
	for range 2 {
		if err := f.service.Sessions.Sweep(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	var state string
	var n int
	if err := f.db.QueryRow(`SELECT state,(SELECT count(*) FROM audit WHERE organization_id=? AND target=? AND action='booking.expired')
		FROM support_bookings WHERE id=?`, org, replacement, replacement).Scan(&state, &n); err != nil || state != "expired" || n != 1 {
		t.Fatalf("expiry not idempotent: %s (%d audit rows): %v", state, n, err)
	}
}

func TestBookingWebClaimAssistAndUsage(t *testing.T) {
	f := newAssistFixture(t)
	f.now.Store(time.Now().Unix())
	platformRelay(t, f, "r1")
	owner, device := organizationFixtureAccount(t, f, "booking-web-owner", "user")
	tech, techDevice := organizationFixtureAccount(t, f, "booking-web-tech", "user")
	org := organizationCreate(t, device, "Booking web")
	code, _ := organizationInvite(t, device, org)
	organizationWrite(t, techDevice, organizationAccept(t, code))
	machine := organizationBind(t, f, device)
	organizationWrite(t, device, organizationCommand(t, "assign-machine", org, machine))
	base := "/me/organizations/" + org + "/booking"
	manager, member := newBrowser(f), newBrowser(f)
	manager.login(owner.Username, syntheticPass, "")
	member.login(tech.Username, syntheticPass, "")
	s := f.service.Sessions
	actor := auth.Actor{AccountID: owner.ID}
	desk := func(actor auth.Actor, req sessions.DeskChange) string {
		t.Helper()
		req.Mutation = organizationCommand(t, "", "", "").MutationID
		id, err := s.ChangeDesk(t.Context(), actor, org, req)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	ticket := desk(actor, sessions.DeskChange{Action: "create", Subject: "Booking to assist", SLAMinutes: 30})
	guest, invite := assistGuestToken(t), assistInvitation(t)
	guestAssist(t, f, guest, invite, http.StatusOK)
	desk(actor, sessions.DeskChange{Action: "link", ID: ticket, Revision: 1, Code: invite.Code})

	start, end := time.Unix(f.now.Load(), 0).UTC(), time.Unix(f.now.Load()+180, 0).UTC()
	page := manager.get(base, http.StatusOK).body
	shiftForm := organizationForm(t, page, "add-shift")
	shiftForm.Set("machine", machine)
	shiftForm.Set("zone", "UTC")
	shiftForm.Set("start", start.Format("2006-01-02T15:04:05-07:00"))
	shiftForm.Set("end", end.Format("2006-01-02T15:04:05-07:00"))
	shiftForm.Set("capacity", "1")
	manager.post(base, shiftForm, http.StatusSeeOther)
	plan := organizationForm(t, manager.get(base, http.StatusOK).body, "book")
	plan.Set("start", shiftForm.Get("start"))
	plan.Set("end", shiftForm.Get("end"))
	plan.Set("ticket", ticket)
	memberPlan := maps.Clone(plan)
	memberPlan.Set("csrf", hidden(t, member.get(base, http.StatusOK).body, "csrf"))
	member.post(base, memberPlan, http.StatusForbidden)
	booked := manager.post(base, plan, http.StatusSeeOther).header.Get("Location")
	_, bookedID, _ := strings.Cut(booked, "#")
	claim := organizationForm(t, member.get(base, http.StatusOK).body, "claim-seat")
	member.post(base, claim, http.StatusSeeOther)
	member.post(base, claim, http.StatusSeeOther)
	fail(t, techDevice, http.MethodPost, wire.AssistDevicePath, wire.AssistRequest{Action: wire.AssistClaim, Code: invite.Code}, wire.CodeNotFound)
	desk(auth.Actor{AccountID: tech.ID}, sessions.DeskChange{Action: "claim", ID: ticket, Revision: 2})
	state := signed[wire.AssistStatusResponse](t, techDevice, http.MethodPost, wire.AssistDevicePath,
		wire.AssistRequest{Action: wire.AssistClaim, Code: invite.Code}, http.StatusOK)
	if state.State != wire.AssistConfirmation || state.Handoff != nil {
		t.Fatal("seat claim bypassed onsite consent")
	}
	f.now.Add(4)
	guestAssist(t, f, guest, wire.AssistRequest{Action: wire.AssistDecide, Invite: invite.Invite, Decision: wire.AssistView}, http.StatusOK)
	signed[wire.AssistStatusResponse](t, techDevice, http.MethodPost, wire.AssistDevicePath,
		wire.AssistRequest{Action: wire.AssistHandoff, Invite: invite.Invite}, http.StatusOK)
	guestAssist(t, f, guest, wire.AssistRequest{Action: wire.AssistConnected, Invite: invite.Invite}, http.StatusOK)
	f.now.Add(9)
	guestAssist(t, f, guest, wire.AssistRequest{Action: wire.AssistClose, Invite: invite.Invite}, http.StatusOK)
	signed[wire.PresenceResponse](t, techDevice, http.MethodPost, "/presence", wire.PresenceRequest{}, http.StatusOK)
	body := manager.get(base, http.StatusOK).body
	for _, sample := range []string{"9 秒", "13 席位秒", "已释放", "当前在线组织账号数 <strong>1</strong>"} {
		if !strings.Contains(body, sample) {
			t.Fatalf("report missing %q", sample)
		}
	}
	if strings.Contains(member.get(base, http.StatusOK).body, "使用报表") {
		t.Fatal("member saw management report")
	}
	again := desk(actor, sessions.DeskChange{Action: "create", Subject: "Capacity after interruption", SLAMinutes: 30})
	plan = organizationForm(t, body, "book")
	plan.Set("start", shiftForm.Get("start"))
	plan.Set("end", shiftForm.Get("end"))
	plan.Set("ticket", again)
	manager.post(base, plan, http.StatusSeeOther)
	var releaseCount int
	if err := f.db.QueryRow(`SELECT count(*) FROM audit WHERE organization_id=? AND target=? AND action='booking.released'`, org, bookedID).Scan(&releaseCount); err != nil || releaseCount != 1 {
		t.Fatalf("interrupted seat release: audit=%d: %v", releaseCount, err)
	}
}
