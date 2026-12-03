package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/organizations"
)

func TestIntegrationV1IsolationAndHumanReview(t *testing.T) {
	f := newFixture(t, false)
	owner, host := organizationFixtureAccount(t, f, "integration-owner", "user")
	_, otherHost := organizationFixtureAccount(t, f, "integration-other", "user")
	org := organizationCreate(t, host, "Synthetic integration")
	other := organizationCreate(t, otherHost, "Other synthetic tenant")
	machine, otherMachine := organizationBind(t, f, host), organizationBind(t, f, otherHost)
	organizationWrite(t, host, organizationCommand(t, "assign-machine", org, machine))
	organizationWrite(t, otherHost, organizationCommand(t, "assign-machine", other, otherMachine))
	code, _ := organizationInvite(t, host, org)
	organizationWrite(t, otherHost, organizationAccept(t, code))

	api := func(org, machine string) string {
		return wire.APIPrefix + "/integrations/organizations/" + org + "/devices/" + machine
	}
	base, page := api(org, machine), "/me/organizations/"+org+"/integrations"
	browser := newBrowser(f)
	browser.login("integration-owner", syntheticPass, "")
	form := organizationForm(t, browser.get(page, http.StatusOK).body, "issue")
	form.Set("device", machine)
	form.Set("minutes", "15")
	form["scope"] = []string{"devices:read", "assist:create", "assist:read", "assist:revoke"}
	body := browser.post(page, form, http.StatusOK).body
	match := regexp.MustCompile(`readonly value="([A-Za-z0-9_-]{43})"`).FindStringSubmatch(body)
	if len(match) != 2 || strings.Contains(browser.get(page, http.StatusOK).body, match[1]) {
		t.Fatal("expected a secret shown once")
	}
	token := match[1]
	call := func(method, path, secret, mutation, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(t.Context())
		req.Header.Set("Authorization", "Bearer "+secret)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", mutation)
		out := httptest.NewRecorder()
		f.test.Config.Handler.ServeHTTP(out, req)
		return out
	}
	check := func(method, path, secret, mutation, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		out := call(method, path, secret, mutation, body)
		if out.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, path, out.Code, status, out.Body)
		}
		return out
	}
	out := check("GET", base, token, "", "", http.StatusOK)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(out.Body.Bytes(), &fields); err != nil || len(fields) != 2 || fields["id"] == nil || fields["online"] == nil {
		t.Fatalf("unexpected device fields: %s", out.Body)
	}
	python, _ := exec.LookPath("python3")
	sdk := func(want string, arguments ...string) {
		t.Helper()
		if python == "" {
			return
		}
		args := append([]string{"../../../examples/integration-v1/demo.py", f.test.URL, org, machine}, arguments...)
		command := exec.CommandContext(t.Context(), python, args...)
		command.Env = append(os.Environ(), "QUIETDESK_DEMO_TOKEN="+token, "PYTHONDONTWRITEBYTECODE=1")
		output, err := command.CombinedOutput()
		if err != nil || !strings.Contains(string(output), want) {
			t.Fatalf("SDK loopback %s example: %v, %s", arguments[0], err, output)
		}
	}
	sdk(machine, "device")

	check("GET", api(org, otherMachine), token, "", "", http.StatusForbidden)
	check("GET", api(other, machine), token, "", "", http.StatusForbidden)
	check("GET", wire.APIPrefix+"/organizations/"+org+"/audit", token, "", "", http.StatusForbidden)
	readOnly, err := f.service.Organizations.IssueIntegrationKey(t.Context(), owner.ID, org, machine, []string{"devices:read"}, 1)
	if err != nil {
		t.Fatal(err)
	}
	mutation := organizationCommand(t, "", "", "").MutationID
	create := base + "/assistance"
	payload := `{"reason":"connectivity"}`
	check("POST", create, readOnly.Secret, mutation, payload, http.StatusForbidden)
	check("POST", create, token, mutation, `{"reason":"connectivity","terminal":true}`, http.StatusBadRequest)
	check("POST", create, token, mutation, `{"reason":"connectivity","reason":"guided-review"}`, http.StatusBadRequest)

	var workers sync.WaitGroup
	responses := make(chan *httptest.ResponseRecorder, 6)
	for range cap(responses) {
		workers.Go(func() { responses <- call("POST", create, token, mutation, payload) })
	}
	workers.Wait()
	close(responses)
	var id string
	for response := range responses {
		var request organizations.IntegrationReceipt
		if response.Code != http.StatusOK || json.Unmarshal(response.Body.Bytes(), &request) != nil ||
			request.ID == "" {
			t.Fatalf("concurrent submission: %d %s", response.Code, response.Body)
		}
		if id != "" && id != request.ID {
			t.Fatal("retry issued a different request")
		}
		id = request.ID
	}
	check("POST", create, token, mutation, `{"reason":"guided-review"}`, http.StatusConflict)
	status := create + "/" + id
	sdk(id, "submit", mutation)
	check("GET", status, id, "", "", http.StatusForbidden)
	check("POST", status, token, "", "", http.StatusNotFound)
	secondKey, err := f.service.Organizations.IssueIntegrationKey(t.Context(), owner.ID, org, machine, []string{"assist:read", "devices:read"}, 15)
	if err != nil {
		t.Fatal(err)
	}
	check("GET", status, secondKey.Secret, "", "", http.StatusNotFound)
	check("GET", base, secondKey.Secret, "", "", http.StatusOK)

	approval := organizationForm(t, browser.get(page, http.StatusOK).body, "approved")
	noncustodian := newBrowser(f)
	noncustodian.login("integration-other", syntheticPass, "")
	copied := noncustodian.get(page, http.StatusOK).body
	approval.Set("csrf", hidden(t, copied, "csrf"))
	noncustodian.post(page, approval, http.StatusNotFound)
	approval = organizationForm(t, browser.get(page, http.StatusOK).body, "approved")
	browser.post(page, approval, http.StatusSeeOther)
	if got := check("GET", status, token, "", "", http.StatusOK); !strings.Contains(got.Body.String(), `"state":"approved"`) {
		t.Fatalf("approval state: %s", got.Body)
	}

	sdk("approved", "status", id)
	sdk("revoked", "revoke", id)
	check("DELETE", status, token, "", "", http.StatusOK)
	check("DELETE", status, token, "", "", http.StatusOK)
	if got := check("POST", create, token, mutation, payload, http.StatusOK); strings.Contains(got.Body.String(), `"state"`) {
		t.Fatalf("create-only operation exposed request state: %s", got.Body)
	}
	if got := check("GET", status, token, "", "", http.StatusOK); !strings.Contains(got.Body.String(), `"state":"revoked"`) {
		t.Fatalf("retry resurrected revoked request: %s", got.Body)
	}
	form = organizationForm(t, browser.get(page, http.StatusOK).body, "revoke-key")
	// The key list is ordered by expiry. Select the token used for the request.
	var idKey string
	if err := f.db.QueryRow(`SELECT key_id FROM organization_integration_requests WHERE id=?`, id).Scan(&idKey); err != nil {
		t.Fatal(err)
	}
	form.Set("id", idKey)
	browser.post(page, form, http.StatusSeeOther)
	check("GET", status, token, "", "", http.StatusForbidden)
	f.now.Add(60)
	check("GET", base, readOnly.Secret, "", "", http.StatusForbidden)
	organizationWrite(t, host, organizationCommand(t, "release-machine", org, machine))
	organizationWrite(t, host, organizationCommand(t, "assign-machine", org, machine))
	check("GET", base, secondKey.Secret, "", "", http.StatusForbidden)
	if got := check("GET", status, token, "", "", http.StatusForbidden); strings.Contains(got.Body.String(), id) {
		t.Fatal("revoked handle exposed request details")
	}

	var created, approved, revoked, invites, sessions int
	err = f.db.QueryRow(`SELECT
		(SELECT count(*) FROM audit WHERE organization_id=? AND correlation_id=? AND action='organization.integration.request.created'),
		(SELECT count(*) FROM audit WHERE organization_id=? AND correlation_id=? AND action='organization.integration.request.approved'),
		(SELECT count(*) FROM audit WHERE organization_id=? AND correlation_id=? AND action='organization.integration.request.revoked'),
		(SELECT count(*) FROM assist_invites),(SELECT count(*) FROM assist_sessions)`, org, id, org, id, org, id).
		Scan(&created, &approved, &revoked, &invites, &sessions)
	if err != nil || created != 1 || approved != 1 || revoked != 1 || invites != 0 || sessions != 0 {
		t.Fatalf("audit or session boundary: created=%d approved=%d revoked=%d invites=%d sessions=%d err=%v",
			created, approved, revoked, invites, sessions, err)
	}
}
