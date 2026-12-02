package server

import (
	"bytes"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/testclient"
)

func requestApproval(t *testing.T, client *testclient.Client, username string) wire.DeviceApprovalPollRequest {
	t.Helper()
	result := signed[wire.DeviceApprovalPending](t, client, http.MethodPost, "/auth/login",
		wire.LoginRequest{Username: username, Password: syntheticPass, Device: client.Device}, http.StatusAccepted)
	if result.Status != "pending" || result.Approval == nil || !wire.ValidDeviceApprovalID(result.Approval.PollToken) {
		t.Fatal("authenticated new device did not receive a pending challenge")
	}
	return wire.DeviceApprovalPollRequest{PollToken: result.Approval.PollToken}
}

func TestNewDeviceApprovalEnforcesOwnershipAndEnrollment(t *testing.T) {
	f := newFixture(t, false)
	owner, outsider := f.create("approval-owner"), f.create("approval-outsider")
	browser := newBrowser(f)
	browser.login(owner.Username, syntheticPass, "")
	csrf := hidden(t, browser.get("/me/security", http.StatusOK).body, "csrf")
	browser.post("/me/security", url.Values{"csrf": {csrf}, "action": {"security-preferences"}, "deviceApproval": {"on"}}, http.StatusOK)
	first, other, candidate := f.device(), f.device(), f.device()
	f.logIn(first, owner.Username) // There is no existing valid device to approve this first login.
	f.logIn(other, outsider.Username)
	candidate.Device.Platform = wire.PlatformLinux
	request := requestApproval(t, candidate, owner.Username)

	var storedHash []byte
	digest, err := auth.TokenDigest(request.PollToken)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.db.QueryRow(`SELECT poll_token_hash FROM device_approvals WHERE account_id=?`, owner.ID).Scan(&storedHash); err != nil ||
		!bytes.Equal(digest, storedHash) || bytes.Equal(storedHash, []byte(request.PollToken)) {
		t.Fatal("pending token was not stored as a digest")
	}
	if poll := signed[wire.DeviceApprovalPending](t, candidate, http.MethodPost, "/auth/device-approval/poll", request, http.StatusAccepted); poll.Status != "pending" || poll.Approval != nil {
		t.Fatal("pending poll returned unexpected state")
	}
	fail(t, other, http.MethodPost, "/auth/device-approval/poll", request, wire.CodeBadSignature)
	fail(t, candidate, http.MethodGet, "/devices", nil, wire.CodeDeviceRevoked)
	fail(t, candidate, http.MethodPost, "/device/cert", wire.EmptyRequest{}, wire.CodeDeviceRevoked)
	fail(t, candidate, http.MethodPost, "/lines/platform/enroll", wire.EmptyRequest{}, wire.CodeDeviceRevoked)
	directory := signed[wire.DirectoryResponse](t, first, http.MethodGet, "/devices", nil, http.StatusOK)
	if len(directory.Devices) != 1 || directory.Devices[0].UUID != first.Device.UUID {
		t.Fatal("pending device was visible in the account directory")
	}
	if outsiderList := signed[wire.DeviceApprovalsResponse](t, other, http.MethodGet, "/enroll/approvals", nil, http.StatusOK); len(outsiderList.Approvals) != 0 {
		t.Fatal("different account saw pending devices")
	}
	if legacy := signed[wire.DeviceApprovalsResponse](t, first, http.MethodGet, "/enroll/approvals", nil, http.StatusOK); len(legacy.Approvals) != 0 {
		t.Fatal("legacy client received a pending Linux approval")
	}
	list := signed[wire.DeviceApprovalsResponse](t, first, http.MethodGet, "/enroll/approvals?"+wire.LinuxDevicesQuery+"=1", nil, http.StatusOK)
	if len(list.Approvals) != 1 || list.Approvals[0].ExpiresAt-list.Approvals[0].CreatedAt != 900 || !list.Approvals[0].Valid() {
		t.Fatal("wrong scoped pending approval metadata")
	}
	id := list.Approvals[0].ID
	fail(t, other, http.MethodPost, "/enroll/approvals/"+id, wire.DeviceApprovalDecision{Approve: true}, wire.CodeNotFound)
	view := browser.get("/me/devices", http.StatusOK).body
	if !strings.Contains(view, id) || !strings.Contains(view, "待批准的新设备") || strings.Contains(view, request.PollToken) {
		t.Fatal("web approval listing did not render safely")
	}
	browser.post("/me/devices", url.Values{"csrf": {csrf}, "action": {"approve-new"}, "approvalID": {id}}, http.StatusSeeOther)
	login := signed[wire.LoginResponse](t, candidate, http.MethodPost, "/auth/device-approval/poll", request, http.StatusOK)
	if login.Cert == "" || login.Account.ID != owner.ID || login.Device.UUID != candidate.Device.UUID {
		t.Fatal("registered credentials were not bound to the approved device")
	}
	fail(t, candidate, http.MethodPost, "/auth/device-approval/poll", request, wire.CodeExpired)
	f.logIn(candidate, owner.Username) // An already active device never repeats approval.

	denied := f.device()
	rejected := requestApproval(t, denied, owner.Username)
	list = signed[wire.DeviceApprovalsResponse](t, first, http.MethodGet, "/enroll/approvals", nil, http.StatusOK)
	if len(list.Approvals) != 1 {
		t.Fatal("unexpected pending count for denial")
	}
	result := signed[wire.OKResponse](t, first, http.MethodPost, "/enroll/approvals/"+list.Approvals[0].ID,
		wire.DeviceApprovalDecision{Approve: false}, http.StatusOK)
	if !result.OK {
		t.Fatal("signed denial did not acknowledge")
	}
	fail(t, denied, http.MethodPost, "/auth/device-approval/poll", rejected, wire.CodeDenied)
	fail(t, denied, http.MethodPost, "/auth/device-approval/poll", requestApproval(t, denied, owner.Username), wire.CodeDenied)

	expiring := f.device()
	expired := requestApproval(t, expiring, owner.Username)
	list = signed[wire.DeviceApprovalsResponse](t, first, http.MethodGet, "/enroll/approvals", nil, http.StatusOK)
	if len(list.Approvals) != 1 {
		t.Fatal("unexpected pending count for expiration")
	}
	f.now.Add(900)
	fail(t, expiring, http.MethodPost, "/auth/device-approval/poll", expired, wire.CodeExpired)
	fail(t, first, http.MethodPost, "/enroll/approvals/"+list.Approvals[0].ID, wire.DeviceApprovalDecision{Approve: true}, wire.CodeNotFound)
	var actions int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE action IN ('device.approval.approved','device.approval.denied')`).Scan(&actions); err != nil || actions != 2 {
		t.Fatal("approval and denial were not both audited")
	}
	f.assertLogSafe(request.PollToken, rejected.PollToken, expired.PollToken, syntheticPass)
}

func TestApprovalLinkAndExplicitDeviceCodeCompatibility(t *testing.T) {
	f := newFixture(t, false)
	account := f.create("approval-enroll")
	owner, linked, codeDevice := f.device(), f.device(), f.device()
	f.logIn(owner, account.Username)
	if _, err := f.db.Exec(`UPDATE accounts SET device_approval_required=1 WHERE id=?`, account.ID); err != nil {
		t.Fatal(err)
	}
	link := signed[wire.EnrollmentTokenResponse](t, owner, http.MethodPost, "/enroll/tokens", wire.EmptyRequest{}, http.StatusOK)
	linkInput := wire.EnrollRequest{Token: link.Token, Device: linked.Device}
	pending := signed[wire.DeviceApprovalPending](t, linked, http.MethodPost, "/auth/enroll", linkInput, http.StatusAccepted)
	if pending.Approval == nil || pending.Status != "pending" {
		t.Fatal("enrollment link bypassed new device approval")
	}
	fail(t, linked, http.MethodPost, "/auth/enroll", linkInput, wire.CodeTokenInvalid)

	proof := obtainProof(t, f, wire.POWDeviceCode)
	code := signed[wire.DeviceCodeResponse](t, codeDevice, http.MethodPost, "/auth/device-code",
		wire.DeviceCodeRequest{Device: codeDevice.Device, POW: &proof}, http.StatusOK)
	signed[wire.OKResponse](t, owner, http.MethodPost, "/enroll/device-code/"+code.UserCode+"/approve",
		wire.DeviceCodeApprovalRequest{Approve: true}, http.StatusOK)
	login := signed[wire.LoginResponse](t, codeDevice, http.MethodPost, "/auth/device-code/poll",
		wire.DeviceCodePollRequest{PollToken: code.PollToken}, http.StatusOK)
	if login.Cert == "" || login.Approval != nil {
		t.Fatal("explicit approval through a signed current device was requested a second time")
	}
}
