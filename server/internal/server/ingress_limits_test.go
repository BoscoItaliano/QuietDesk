package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/mail"
	"quietdesk/server/internal/testclient"
)

func TestRegistrationLimitsNormalizedUsernameAndMailboxWithoutCrossCharging(t *testing.T) {
	f := newFixture(t, true)
	f.update(func(settings *config.Settings) {
		settings.Registration = wire.RegistrationOpen
		settings.Limits.RegisterIP = config.Bucket{Count: 1, Seconds: 3600}
	})
	register := func(username, email, ip string) (wire.AccountSummary, error) {
		t.Helper()
		return f.service.Accounts.Register(t.Context(), accounts.Registration{
			NewAccount: accounts.NewAccount{Username: username, Email: email, Password: syntheticPass},
			POW:        serviceProof(t, f.service.Proofs, wire.POWRegister),
			IP:         ip,
		})
	}
	first, err := register("first-user", "first@example.test", "192.0.2.10")
	if err != nil || first.ID == "" {
		t.Fatal("first valid registration failed", err)
	}
	if _, err := register(" FIRST-USER ", "second@example.test", "192.0.2.11"); !isCode(err, wire.CodeRateLimited) {
		t.Fatal("normalized username bypassed its intake budget on another IP", err)
	}
	if _, err := register("second-user", " FIRST@EXAMPLE.TEST ", "192.0.2.12"); !isCode(err, wire.CodeRateLimited) {
		t.Fatal("normalized email bypassed its intake budget on another IP", err)
	}
	if second, err := register("second-user", "second@example.test", "192.0.2.13"); err != nil || second.ID == "" {
		t.Fatal("an exhausted identity also charged a distinct identity", err)
	}
	if _, err := register("third-user", "third@example.test", "192.0.2.13"); !isCode(err, wire.CodeRateLimited) {
		t.Fatal("registration IP budget did not cover distinct identities", err)
	}
}

func TestRecoveryLimitsSourceAndNormalizedMailboxIndependently(t *testing.T) {
	f := newFixture(t, true)
	f.update(func(settings *config.Settings) {
		settings.Limits.LoginIP = config.Bucket{Count: 1, Seconds: 60}
		settings.Limits.MailPerAddress = config.Bucket{Count: 1, Seconds: 3600}
	})
	recoverPassword := func(email, ip string) error {
		t.Helper()
		proof := serviceProof(t, f.service.Proofs, wire.POWForgot)
		return f.service.Accounts.RequestEmailCode(t.Context(), email, mail.Reset, proof, ip)
	}
	if err := recoverPassword("unknown@example.test", "192.0.2.20"); err != nil {
		t.Fatal("first unregistered mailbox request must return the generic success", err)
	}
	if err := recoverPassword("other@example.test", "192.0.2.20"); !isCode(err, wire.CodeRateLimited) {
		t.Fatal("different email bypassed the same recovery IP budget", err)
	}
	if err := recoverPassword(" UNKNOWN@EXAMPLE.TEST ", "192.0.2.21"); !isCode(err, wire.CodeRateLimited) {
		t.Fatal("different IP bypassed the normalized mailbox recovery budget", err)
	}
	if err := recoverPassword("other@example.test", "192.0.2.22"); err != nil {
		t.Fatal("denial on one IP charged another mailbox", err)
	}
}

func TestDeviceCodeLimitsVerifiedRequesterKeyAndActualApproverAccount(t *testing.T) {
	f := newFixture(t, false)
	f.update(func(settings *config.Settings) {
		settings.Limits.DeviceCodeIP = config.Bucket{Count: 1, Seconds: 3600}
	})
	firstAccount := f.create("code-owner-one")
	secondAccount := f.create("code-owner-two")
	firstApprover, siblingApprover, secondApprover := f.device(), f.device(), f.device()
	f.logIn(firstApprover, firstAccount.Username)
	f.logIn(siblingApprover, firstAccount.Username)
	f.logIn(secondApprover, secondAccount.Username)
	otherBrowser := phaseBrowser(f, secondAccount)
	const issuePath = "/auth/device-code"
	issue := func(client *testclient.Client, source string, status int) wire.DeviceCodeResponse {
		t.Helper()
		body := wire.DeviceCodeRequest{Device: client.Device, POW: serviceProof(t, f.service.Proofs, wire.POWDeviceCode)}
		request, err := client.Request(t.Context(), http.MethodPost, wire.APIPrefix+issuePath, body)
		if err != nil {
			t.Fatal(err)
		}
		request.RemoteAddr = source
		request.RequestURI = request.URL.RequestURI()
		response := httptest.NewRecorder()
		f.test.Config.Handler.ServeHTTP(response, request)
		if response.Code != status {
			t.Fatalf("device code issue status = %d, want %d", response.Code, status)
		}
		if status == http.StatusTooManyRequests {
			var failure wire.ErrorResponse
			if json.Unmarshal(response.Body.Bytes(), &failure) != nil || failure.Error.Code != wire.CodeRateLimited {
				t.Fatal("requester quota returned a different failure")
			}
			return wire.DeviceCodeResponse{}
		}
		var issued wire.DeviceCodeResponse
		if json.Unmarshal(response.Body.Bytes(), &issued) != nil || issued.UserCode == "" || issued.PollToken == "" {
			t.Fatal("valid signing key did not receive a device code")
		}
		return issued
	}

	first, second, denied := f.device(), f.device(), f.device()
	code1 := issue(first, "192.0.2.30:4567", http.StatusOK)
	keyAlias := f.device()
	keyAlias.Key, keyAlias.Device.SignPub = first.Key, first.Device.SignPub
	issue(keyAlias, "192.0.2.31:4567", http.StatusTooManyRequests)
	issue(second, "192.0.2.30:4567", http.StatusTooManyRequests)
	code2 := issue(second, "192.0.2.32:4567", http.StatusOK)
	code3 := issue(denied, "192.0.2.33:4567", http.StatusOK)
	approval := func(code wire.DeviceCodeResponse) string { return "/enroll/device-code/" + code.UserCode + "/approve" }
	poll := func(code wire.DeviceCodeResponse) wire.DeviceCodePollRequest {
		return wire.DeviceCodePollRequest{PollToken: code.PollToken}
	}
	allow := wire.DeviceCodeApprovalRequest{Approve: true}
	signed[wire.OKResponse](t, firstApprover, http.MethodPost, approval(code1), allow, http.StatusOK)
	fail(t, siblingApprover, http.MethodPost, approval(code2), allow, wire.CodeRateLimited)
	signed[wire.DeviceCodePendingResponse](t, second, http.MethodPost, issuePath+"/poll", poll(code2), http.StatusAccepted)
	signed[wire.OKResponse](t, siblingApprover, http.MethodPost, approval(code3), wire.DeviceCodeApprovalRequest{Approve: false}, http.StatusOK)
	fail(t, denied, http.MethodPost, issuePath+"/poll", poll(code3), wire.CodeDenied)
	if granted := signed[wire.LoginResponse](t, first, http.MethodPost, issuePath+"/poll", poll(code1), http.StatusOK); granted.Account.ID != firstAccount.ID {
		t.Fatal("redemption charged the already reserved approval or selected a different account")
	}
	fail(t, secondApprover, http.MethodPost, approval(code1), allow, wire.CodeNotFound)
	phaseRequest(otherBrowser, "/me/enroll", url.Values{"action": {"allow"}, "code": {code2.UserCode}}, http.StatusOK)
	if granted := signed[wire.LoginResponse](t, second, http.MethodPost, issuePath+"/poll", poll(code2), http.StatusOK); granted.Account.ID != secondAccount.ID {
		t.Fatal("web approval did not enforce the actual signed-in account binding")
	}
	f.assertLogSafe(code1.UserCode, code1.PollToken, code2.UserCode, code2.PollToken, code3.UserCode, code3.PollToken)
}
