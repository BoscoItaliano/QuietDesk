package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/store"
	"quietdesk/server/internal/testclient"
)

func setTemporaryAssist(t *testing.T, f *fixture, enabled bool) {
	t.Helper()
	if err := config.Update(t.Context(), f.db, func(s *config.Settings) error {
		s.TemporaryAssist = enabled
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func newAssistFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, false)
	setTemporaryAssist(t, f, true)
	return f
}

func TestTemporaryAssistOperatorOptIn(t *testing.T) {
	f := newFixture(t, false)
	f.now.Store(time.Now().Unix())
	platformRelay(t, f, "r1")
	info := func() wire.ServerFeatures {
		t.Helper()
		response, err := f.test.Client().Get(f.test.URL + wire.APIPrefix + "/server/info")
		if err != nil {
			t.Fatal(err)
		}
		return decodeResponse[wire.ServerInfo](t, response, http.StatusOK).Features
	}
	if features := info(); !features.IDConnect || !features.PlatformRelay || features.TemporaryAssist {
		t.Fatal("existing ID and relay settings must not enable temporary assistance")
	}
	token, req := assistGuestToken(t), assistInvitation(t)
	guestAssist(t, f, token, req, http.StatusForbidden)
	setTemporaryAssist(t, f, true)
	if !info().TemporaryAssist {
		t.Fatal("assistance is unavailable after opt-in")
	}
	guestAssist(t, f, token, req, http.StatusOK)
	setTemporaryAssist(t, f, false)
	state := guestAssist(t, f, token, wire.AssistRequest{Action: wire.AssistStatus, Invite: req.Invite}, http.StatusOK)
	if state.State != wire.AssistRevoked || state.Reason != "service_disabled" {
		t.Fatalf("operator disable did not revoke invitation: %v", state.State)
	}
}

func guestAssist(t *testing.T, f *fixture, token string, req wire.AssistRequest, status int) wire.AssistStatusResponse {
	t.Helper()
	req.GuestToken = token
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	response, err := f.test.Client().Post(f.test.URL+wire.APIPrefix+wire.AssistGuestPath, "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return decodeResponse[wire.AssistStatusResponse](t, response, status)
}

func assistInvitation(t *testing.T) wire.AssistRequest {
	t.Helper()
	req, err := kernel.NewAssistInvitation()
	if err != nil {
		t.Fatal(err)
	}
	return req
}

func assistGuestToken(t *testing.T) string {
	t.Helper()
	token, err := wire.GenerateEnrollmentToken()
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func TestAssistAtomicClaimRestartAndConfirmationTimeout(t *testing.T) {
	f := newAssistFixture(t)
	tech1, _ := sessionDevice(f, "assist-first")
	tech2, _ := sessionDevice(f, "assist-second")
	token, create := assistGuestToken(t), assistInvitation(t)
	initial := guestAssist(t, f, token, create, http.StatusOK)
	if retry := guestAssist(t, f, token, create, http.StatusOK); retry != initial || retry.State != wire.AssistWaiting {
		t.Fatal("create retry changed the invitation")
	}
	claim := wire.AssistRequest{Action: wire.AssistClaim, Code: create.Code}
	type result struct {
		client *testclient.Client
		state  int
		err    error
	}
	results := make(chan result, 2)
	for _, c := range []*testclient.Client{tech1, tech2} {
		go func() {
			response, err := c.Do(t.Context(), http.MethodPost, wire.APIPrefix+wire.AssistDevicePath, claim)
			if err != nil {
				results <- result{err: err}
				return
			}
			defer response.Body.Close()
			results <- result{client: c, state: response.StatusCode}
		}()
	}
	var winner, loser *testclient.Client
	for range 2 {
		r := <-results
		switch r.state {
		case http.StatusOK:
			if winner != nil {
				t.Fatal("both technicians claimed the code")
			}
			winner = r.client
		case http.StatusNotFound:
			loser = r.client
		default:
			t.Fatalf("unexpected claim result: %d %v", r.state, r.err)
		}
	}
	if winner == nil || loser == nil {
		t.Fatal("expected one winner and one loser")
	}
	var dbFile string
	var seq int
	var name string
	if err := f.db.QueryRow("PRAGMA database_list").Scan(&seq, &name, &dbFile); err != nil {
		t.Fatal(err)
	}
	f.test.Close()
	if err := f.db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(t.Context(), filepath.Dir(dbFile), false)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	ring := f.ring
	ring.DB = reopened
	restarted := httptest.NewServer(Routes(reopened, ring, Options{ServerID: f.issuer,
		Mount: func(_ *http.ServeMux, services *Services) { f.service = services }}, nil))
	defer restarted.Close()
	f.db, f.test = reopened, restarted
	winner.BaseURL, loser.BaseURL = restarted.URL, restarted.URL
	confirmation := signed[wire.AssistStatusResponse](t, winner, http.MethodPost, wire.AssistDevicePath, claim, http.StatusOK)
	if confirmation.State != wire.AssistConfirmation || confirmation.Invite != create.Invite || confirmation.Handoff != nil {
		t.Fatal("claim retry failed to recover the original confirmation across restart")
	}
	status := wire.AssistRequest{Action: wire.AssistStatus, Invite: create.Invite}
	fail(t, loser, http.MethodPost, wire.AssistDevicePath, status, wire.CodeNotFound)
	fail(t, winner, http.MethodPost, wire.AssistDevicePath,
		wire.AssistRequest{Action: wire.AssistDecide, Invite: create.Invite, Decision: wire.AssistView}, wire.CodeNotAllowed)
	f.now.Store(confirmation.ExpiresAt)
	if err := f.service.Sessions.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	expired := guestAssist(t, f, token, status, http.StatusOK)
	if expired.State != wire.AssistExpired || expired.Reason != "confirmation_timeout" || expired.PollAfter != 0 {
		t.Fatal("claim did not expire at the server deadline")
	}
	assertScalar(t, f, "SELECT count(*) FROM audit WHERE action='assist.confirmation'", 1)
	assertScalar(t, f, "SELECT count(*) FROM audit WHERE action='assist.expired'", 1)
	assertScalar(t, f, "SELECT count(*) FROM assist_sessions", 0)
	assertScalar(t, f, "SELECT count(*) FROM sessions", 0)
	assertScalar(t, f, "SELECT count(*) FROM hs_grants", 0)
	if strings.Contains(f.logs.output(), create.Code) || strings.Contains(f.logs.output(), token) {
		t.Fatal("request logs contain assistance credentials")
	}
}

func TestAssistDenialRevocationAndAccountSwitch(t *testing.T) {
	f := newAssistFixture(t)
	tech, _ := sessionDevice(f, "assist-originator")
	run := func() (wire.AssistRequest, string) {
		create, token := assistInvitation(t), assistGuestToken(t)
		signed[wire.AssistStatusResponse](t, tech, http.MethodPost, wire.AssistDevicePath, create, http.StatusOK)
		claim := guestAssist(t, f, token, wire.AssistRequest{Action: wire.AssistClaim, Code: create.Code}, http.StatusOK)
		if claim.State != wire.AssistConfirmation || claim.Technician == "" || claim.Invite != create.Invite {
			t.Fatal("guest did not receive the technician's verified display name")
		}
		return create, token
	}
	denied, guest := run()
	decision := wire.AssistRequest{Action: wire.AssistDecide, Invite: denied.Invite, Decision: wire.AssistDeny}
	if reply := guestAssist(t, f, guest, decision, http.StatusOK); reply.State != wire.AssistDenied {
		t.Fatal("host denial did not settle the invitation")
	}
	decision.Decision = wire.AssistView
	if reply := guestAssist(t, f, guest, decision, http.StatusOK); reply.State != wire.AssistDenied {
		t.Fatal("approval replay reopened a denied invitation")
	}

	revoked, guest := run()
	closeRequest := wire.AssistRequest{Action: wire.AssistClose, Invite: revoked.Invite}
	signed[wire.AssistStatusResponse](t, tech, http.MethodPost, wire.AssistDevicePath, closeRequest, http.StatusOK)
	decision.Invite = revoked.Invite
	if reply := guestAssist(t, f, guest, decision, http.StatusOK); reply.State != wire.AssistRevoked || reply.Handoff != nil {
		t.Fatal("revocation lost to a late approval")
	}

	switched, guest := run()
	newAccount := f.create("assist-switched")
	if _, err := f.db.ExecContext(t.Context(), "UPDATE devices SET account_id=? WHERE uuid=?", newAccount.ID, tech.Device.UUID); err != nil {
		t.Fatal(err)
	}
	status := wire.AssistRequest{Action: wire.AssistStatus, Invite: switched.Invite}
	fail(t, tech, http.MethodPost, wire.AssistDevicePath, status, wire.CodeNotFound)
	if reply := guestAssist(t, f, guest, status, http.StatusOK); reply.State != wire.AssistRevoked || reply.Reason != "technician_unavailable" {
		t.Fatal("guest could not observe a technician account switch")
	}
	assertScalar(t, f, "SELECT count(*) FROM assist_sessions", 0)
}

func TestAssistGuestCodeGuessLimit(t *testing.T) {
	f := newAssistFixture(t)
	f.update(func(settings *config.Settings) { settings.Limits.SessionIP = config.Bucket{Count: 1, Seconds: 60} })
	token := assistGuestToken(t)
	invite := assistInvitation(t)
	guess := wire.AssistRequest{Action: wire.AssistClaim, Code: invite.Code}
	guestAssist(t, f, token, guess, http.StatusNotFound)
	guestAssist(t, f, assistGuestToken(t), guess, http.StatusTooManyRequests)
	f.now.Add(60)
	guestAssist(t, f, token, guess, http.StatusNotFound)
}

func TestAssistGuestKernelCannotReadAccountDirectory(t *testing.T) {
	f := newAssistFixture(t)
	k, err := kernel.Open(kernel.Options{StateDir: filepath.Join(t.TempDir(), "account"), StorageKey: make([]byte, 32), DefaultServer: f.test.URL, AllowLoopbackHTTP: true,
		Device: kernel.DeviceMetadata{Name: "Guest fixture", Platform: "macos", AppVersion: "0.8.0", OSVersion: "14"}})
	if err != nil {
		t.Fatal(err)
	}
	defer k.Close()
	guest, err := k.NewAssistGuest()
	if err != nil {
		t.Fatal(err)
	}
	invite := assistInvitation(t)
	reply, err := guest.Request(t.Context(), invite)
	if err != nil || reply.State != wire.AssistWaiting {
		t.Fatalf("logged-out kernel could not start guest assistance: %v", err)
	}
	token := assistGuestToken(t)
	guestAssist(t, f, token, assistInvitation(t), http.StatusOK)
	for _, path := range []string{"/devices", "/events", "/lines", "/relay/tickets"} {
		method := http.MethodGet
		if path == "/relay/tickets" {
			method = http.MethodPost
		}
		req, err := http.NewRequestWithContext(t.Context(), method, f.test.URL+wire.APIPrefix+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := f.test.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode < http.StatusBadRequest {
			t.Fatalf("guest reached an account operation: %s %d", path, res.StatusCode)
		}
	}
	guest.Close()
	if _, err := guest.Request(t.Context(), wire.AssistRequest{Action: wire.AssistStatus, Invite: invite.Invite}); !errors.Is(err, context.Canceled) {
		t.Fatalf("closed guest accepted a request: %v", err)
	}
}

func TestAssistRelayUnavailableRetainsConfirmation(t *testing.T) {
	f := newAssistFixture(t)
	f.now.Store(time.Now().Unix())
	tech, _ := sessionDevice(f, "assist-fallback")
	token, create := assistGuestToken(t), assistInvitation(t)
	guestAssist(t, f, token, create, http.StatusOK)
	signed[wire.AssistStatusResponse](t, tech, http.MethodPost, wire.AssistDevicePath,
		wire.AssistRequest{Action: wire.AssistClaim, Code: create.Code}, http.StatusOK)
	decision := wire.AssistRequest{Action: wire.AssistDecide, Invite: create.Invite, Decision: wire.AssistView}
	guestAssist(t, f, token, decision, http.StatusServiceUnavailable)
	status := guestAssist(t, f, token, wire.AssistRequest{Action: wire.AssistStatus, Invite: create.Invite}, http.StatusOK)
	if status.State != wire.AssistConfirmation || status.Handoff != nil {
		t.Fatal("failed relay provisioning changed the guest confirmation")
	}
}

func TestAssistOrganizationScope(t *testing.T) {
	f := newAssistFixture(t)
	_, alpha := organizationFixtureAccount(t, f, "brand-alpha", "user")
	_, beta := organizationFixtureAccount(t, f, "brand-beta", "user")
	orgA := organizationCreate(t, alpha, "Alpha Support")
	orgB := organizationCreate(t, beta, "Beta Support")

	token, create := assistGuestToken(t), assistInvitation(t)
	create.OrganizationID = orgA
	waiting := guestAssist(t, f, token, create, http.StatusOK)
	if waiting.OrganizationID != orgA || waiting.Provider != "Alpha Support" {
		t.Fatalf("wrong initial provider: %+v", waiting)
	}
	claim := wire.AssistRequest{Action: wire.AssistClaim, Code: create.Code}
	fail(t, beta, http.MethodPost, wire.AssistDevicePath, claim, wire.CodeNotFound)
	reply := signed[wire.AssistStatusResponse](t, alpha, http.MethodPost, wire.AssistDevicePath, claim, http.StatusOK)
	if reply.State != wire.AssistConfirmation || reply.Provider != "Alpha Support" || reply.Technician == "" {
		t.Fatalf("wrong technician or provider: %+v", reply)
	}
	decide := wire.AssistRequest{Action: wire.AssistDecide, Invite: create.Invite, Decision: wire.AssistDeny, OrganizationID: orgB}
	guestAssist(t, f, token, decide, http.StatusNotFound)
	decide.OrganizationID = orgA
	if reply := guestAssist(t, f, token, decide, http.StatusOK); reply.State != wire.AssistDenied {
		t.Fatalf("scoped denial failed: %+v", reply)
	}

	token, second := assistGuestToken(t), assistInvitation(t)
	signed[wire.AssistStatusResponse](t, beta, http.MethodPost, wire.AssistDevicePath, second, http.StatusOK)
	claim = wire.AssistRequest{Action: wire.AssistClaim, Code: second.Code, OrganizationID: orgA}
	guestAssist(t, f, token, claim, http.StatusNotFound)
	claim.OrganizationID = orgB
	reply = guestAssist(t, f, token, claim, http.StatusOK)
	if reply.State != wire.AssistConfirmation || reply.Provider != "Beta Support" || reply.OrganizationID != orgB {
		t.Fatalf("second tenant did not confirm: %+v", reply)
	}
	if _, err := f.db.Exec("DELETE FROM organizations WHERE id=?", orgB); err != nil {
		t.Fatal(err)
	}
	status := wire.AssistRequest{Action: wire.AssistStatus, Invite: second.Invite, OrganizationID: orgB}
	if reply := guestAssist(t, f, token, status, http.StatusOK); reply.State != wire.AssistRevoked || reply.Reason != "technician_unavailable" {
		t.Fatalf("organization removal did not revoke assistance: %+v", reply)
	}
}
