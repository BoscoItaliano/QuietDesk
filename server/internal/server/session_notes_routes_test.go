package server

import (
	"net/http"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/testclient"
)

func TestSessionNotesSignedOfflineDelivery(t *testing.T) {
	f := newFixture(t, false)
	f.now.Store(time.Now().Unix())
	viewer, _ := sessionDevice(f, "notes-viewer")
	host, target := sessionDevice(f, "notes-host")
	other := f.device()
	f.logIn(other, "notes-host")
	platformRelay(t, f, "r1")
	report := hostReport()
	report.Relay = &wire.RelayPresence{Node: "r1", Online: true}
	publishPresence(t, host, report)

	request := func(action, session, body string) wire.SessionNotesRequest {
		return wire.SessionNotesRequest{Action: action, Session: session, Body: body}
	}
	call := func(client *testclient.Client, req wire.SessionNotesRequest) []wire.SessionNote {
		t.Helper()
		return signed[wire.SessionNotesResponse](t, client, http.MethodPost, wire.SessionNotesPath, req, http.StatusOK).Notes
	}
	start := func() string {
		t.Helper()
		offer := signed[wire.SessionOffer](t, viewer, http.MethodPost, "/sessions",
			wire.CreateSessionRequest{Target: target.Device.NID}, http.StatusOK)
		signed[wire.SessionHeartbeatResponse](t, host, http.MethodPost, "/sessions/"+offer.Session+"/heartbeat",
			wire.SessionHeartbeatRequest{State: "active", Route: wire.SessionRelay}, http.StatusOK)
		return offer.Session
	}
	end := func(id string) {
		t.Helper()
		signed[wire.OKResponse](t, viewer, http.MethodPost, "/sessions/"+id+"/end",
			wire.EndSessionRequest{Result: wire.SessionOK}, http.StatusOK)
	}

	deliver := start()
	fail(t, other, http.MethodPost, wire.SessionNotesPath, request("allow", deliver, ""), wire.CodeNotFound)
	call(host, request("allow", deliver, ""))
	end(deliver)
	canceled := start()
	call(host, request("allow", canceled, ""))
	end(canceled)
	legacy := start()
	end(legacy)
	fail(t, viewer, http.MethodPost, wire.SessionNotesPath, request("send", legacy, "synthetic without consent"), wire.CodeNotAllowed)
	failed := start()
	call(host, request("allow", failed, ""))
	signed[wire.OKResponse](t, viewer, http.MethodPost, "/sessions/"+failed+"/end",
		wire.EndSessionRequest{Result: wire.SessionFailed}, http.StatusOK)
	fail(t, viewer, http.MethodPost, wire.SessionNotesPath, request("send", failed, "synthetic failed session"), wire.CodeNotAllowed)

	withdrawn := start()
	call(host, request("allow", withdrawn, ""))
	call(host, request("cancel", withdrawn, ""))
	fail(t, host, http.MethodPost, wire.SessionNotesPath, request("allow", withdrawn, ""), wire.CodeNotAllowed)
	end(withdrawn)
	fail(t, viewer, http.MethodPost, wire.SessionNotesPath, request("send", withdrawn, "after withdrawal"), wire.CodeNotAllowed)

	// Let presence expire before sending, then re-publish once the target comes back.
	f.now.Add(int64((10 * time.Minute) / time.Second))
	list := request("list", "", "")
	grants := call(viewer, list)
	if len(grants) != 2 || grants[0].DeviceNID != target.Device.NID || grants[1].DeviceNID != target.Device.NID ||
		grants[0].ExpiresAt != f.now.Load()+int64((7*24*time.Hour-10*time.Minute)/time.Second) {
		t.Fatalf("unexpected targets: %+v", grants)
	}
	send := request("send", deliver, "synthetic offline note")
	call(viewer, send)
	call(viewer, send)
	fail(t, viewer, http.MethodPost, wire.SessionNotesPath, request("send", deliver, "altered body"), wire.CodeNotAllowed)
	call(viewer, request("send", canceled, "synthetic canceled note"))
	call(viewer, request("cancel", canceled, ""))

	publishPresence(t, host, report)
	if notes := call(other, list); len(notes) != 0 {
		t.Fatalf("different device saw recipient notes: %+v", notes)
	}
	fail(t, other, http.MethodPost, wire.SessionNotesPath, request("open", deliver, ""), wire.CodeNotFound)
	fail(t, host, http.MethodPost, wire.SessionNotesPath, request("open", canceled, ""), wire.CodeNotFound)
	if notes := call(host, list); len(notes) != 1 || notes[0].State != "pending" || notes[0].Body != "" {
		t.Fatalf("unexpected unread projection: %+v", notes)
	}
	for range 2 {
		notes := call(host, request("open", deliver, ""))
		if len(notes) != 1 || notes[0].State != "delivered" || notes[0].Body != send.Body {
			t.Fatalf("unexpected open receipt: %+v", notes)
		}
	}
	call(viewer, send)
	f.now.Add(int64(7 * 24 * time.Hour / time.Second))
	if notes := call(host, list); len(notes) != 0 {
		t.Fatalf("expired message remained visible: %+v", notes)
	}
	fail(t, host, http.MethodPost, wire.SessionNotesPath, request("open", deliver, ""), wire.CodeNotFound)
}
