package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"maps"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fxamacker/cbor/v2"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
)

const fixturePasskeyOrigin = "https://account.example.test:8443"
const fixturePasskeyRP = "account.example.test"

type passkeyBrowserOptions struct {
	ID      string
	Options struct {
		PublicKey struct {
			Challenge string
		}
	}
}

// The fixture constructs WebAuthn messages and signs test challenges in memory.
// The server uses the same parser and verifier it uses for browser submissions.
type testPasskey struct {
	t       *testing.T
	key     *ecdsa.PrivateKey
	id      []byte
	counter uint32
}

func newTestPasskey(t *testing.T) *testPasskey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return &testPasskey{t: t, key: key, id: key.X.FillBytes(make([]byte, 32))}
}

func (a *testPasskey) response(challenge, rp, origin, handle string, create bool, flags byte) string {
	a.t.Helper()
	b64 := base64.RawURLEncoding.EncodeToString
	ceremony := "webauthn.get"
	if create {
		ceremony = "webauthn.create"
		flags |= 0x40
	} else {
		a.counter++
	}
	rpHash := sha256.Sum256([]byte(rp))
	data := append([]byte{}, rpHash[:]...)
	data = append(data, flags)
	data = binary.BigEndian.AppendUint32(data, a.counter)
	client, err := json.Marshal(map[string]any{"type": ceremony, "challenge": challenge, "origin": origin, "crossOrigin": false})
	if err != nil {
		a.t.Fatal(err)
	}
	response := map[string]any{"clientDataJSON": b64(client)}
	if create {
		data = append(data, make([]byte, 16)...)
		data = binary.BigEndian.AppendUint16(data, uint16(len(a.id)))
		data = append(data, a.id...)
		cose, err := cbor.Marshal(map[int]any{1: 2, 3: -7, -1: 1,
			-2: a.key.X.FillBytes(make([]byte, 32)), -3: a.key.Y.FillBytes(make([]byte, 32))})
		if err != nil {
			a.t.Fatal(err)
		}
		attestation, err := cbor.Marshal(map[string]any{"fmt": "none", "authData": append(data, cose...), "attStmt": map[string]any{}})
		if err != nil {
			a.t.Fatal(err)
		}
		response["attestationObject"] = b64(attestation)
	} else {
		clientHash := sha256.Sum256(client)
		digest := sha256.Sum256(append(append([]byte{}, data...), clientHash[:]...))
		signature, err := ecdsa.SignASN1(rand.Reader, a.key, digest[:])
		if err != nil {
			a.t.Fatal(err)
		}
		response["authenticatorData"], response["signature"], response["userHandle"] = b64(data), b64(signature), b64([]byte(handle))
	}
	id := b64(a.id)
	raw, err := json.Marshal(map[string]any{"id": id, "rawId": id, "type": "public-key", "response": response, "clientExtensionResults": map[string]any{}})
	if err != nil {
		a.t.Fatal(err)
	}
	return string(raw)
}

func TestWebPasskeyDesktopReverification(t *testing.T) {
	f := newFixtureWithOptions(t, false, func(_ *fixture, options *Options) { options.PublicURL = fixturePasskeyOrigin })
	owner, host := organizationFixtureAccount(t, f, "passkey-owner", "user")
	other, outsider := organizationFixtureAccount(t, f, "passkey-other", "user")
	viewer, replacement := f.device(), f.device()
	f.logIn(viewer, owner.Username)
	f.logIn(replacement, owner.Username)
	org := organizationCreate(t, host, "Passkey fixture")
	machine := organizationBind(t, f, host)
	organizationWrite(t, host, organizationCommand(t, "assign-machine", org, machine))
	encoded, err := json.Marshal([]string{wire.OrganizationHostCapability, wire.OrganizationPolicyCapability,
		wire.ManagedHostAccessCapability, wire.OrganizationDataRulesCapability, wire.OrganizationIdleLockCapability})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE devices SET caps_json=? WHERE uuid IN (?,?,?)`, string(encoded), host.Device.UUID, viewer.Device.UUID, replacement.Device.UUID); err != nil {
		t.Fatal(err)
	}

	b := newBrowser(f)
	b.origin = fixturePasskeyOrigin
	b.login(owner.Username, syntheticPass, "")
	secret, err := auth.NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	key, err := auth.DecodeTOTPSecret(secret)
	if err != nil {
		t.Fatal(err)
	}
	recovery, err := f.service.Accounts.EnableTOTP(t.Context(), owner.ID, secret, auth.TOTPAt(key, f.clock()))
	if err != nil {
		t.Fatal(err)
	}
	nextTOTP := func() string {
		f.now.Add(auth.TOTPPeriod)
		return auth.TOTPAt(key, f.clock())
	}
	path := "/me/organizations/" + org + "?view=access"
	save := func(allow bool) {
		form := organizationForm(t, b.get(path, http.StatusOK).body, "save-data-rules")
		form.Set("verifyViewer", "on")
		if allow {
			form.Set("allowPasskey", "on")
		}
		form.Set("totp", nextTOTP())
		b.post(path, form, http.StatusSeeOther)
	}

	start := func(browser *browserFixture, page string, form url.Values) passkeyBrowserOptions {
		t.Helper()
		form.Set("action", "passkey-start")
		result := browser.post(page, form, http.StatusOK)
		var pending passkeyBrowserOptions
		if err := json.Unmarshal([]byte(result.body), &pending); err != nil || pending.ID == "" || pending.Options.PublicKey.Challenge == "" {
			t.Fatalf("passkey begin: %s (%v)", result.body, err)
		}
		return pending
	}
	finish := func(browser *browserFixture, page string, form url.Values, pending passkeyBrowserOptions, proof string, status int) {
		t.Helper()
		form = maps.Clone(form)
		form.Del("totp")
		form.Set("action", "passkey-finish")
		form.Set("challengeID", pending.ID)
		form.Set("credential", proof)
		browser.post(page, form, status)
	}
	securityPath := "/me/security"
	body := b.get(securityPath, http.StatusOK).body
	if !strings.Contains(body, "登记通行密钥") {
		t.Fatal("registration form is missing")
	}
	enroll := url.Values{"csrf": {hidden(t, body, "csrf")}, "passkeyLabel": {"Fixture first key"}, "totp": {nextTOTP()}}
	first := newTestPasskey(t)
	pending := start(b, securityPath, enroll)
	createProof := first.response(pending.Options.PublicKey.Challenge, fixturePasskeyRP, fixturePasskeyOrigin, "", true, 5)
	b.post(securityPath, url.Values{"csrf": enroll["csrf"], "action": {"passkey-cancel"}, "challengeID": {pending.ID}}, http.StatusOK)
	finish(b, securityPath, enroll, pending, createProof, http.StatusForbidden)
	enroll.Set("totp", nextTOTP())
	pending = start(b, securityPath, enroll)
	createProof = first.response(pending.Options.PublicKey.Challenge, fixturePasskeyRP, fixturePasskeyOrigin, "", true, 5)
	finish(b, securityPath, enroll, pending, createProof, http.StatusOK)
	finish(b, securityPath, enroll, pending, createProof, http.StatusForbidden)
	body = b.get(securityPath, http.StatusOK).body
	if !strings.Contains(body, "Fixture first key") {
		t.Fatal("registered key is missing from account security")
	}

	save(true)
	otherOrg := organizationCreate(t, replacement, "Another tenant")
	otherMachine := organizationBind(t, f, replacement)
	organizationWrite(t, replacement, organizationCommand(t, "assign-machine", otherOrg, otherMachine))
	otherPath := "/me/organizations/" + otherOrg + "?view=access"
	otherSave := organizationForm(t, b.get(otherPath, http.StatusOK).body, "save-data-rules")
	otherSave.Set("verifyViewer", "on")
	otherSave.Set("allowPasskey", "on")
	otherSave.Set("totp", nextTOTP())
	b.post(otherPath, otherSave, http.StatusSeeOther)

	body = b.get(path, http.StatusOK).body
	if !strings.Contains(body, "使用通行密钥") || !strings.Contains(body, "/static/passkeys.js") {
		t.Fatal("desktop passkey form or script is missing")
	}
	form := organizationForm(t, body, "verify-desktop")
	form.Set("viewerDevice", viewer.Device.UUID)
	form.Set("targetMachine", machine)
	issue := wire.OrganizationGrantIssue{OrganizationID: org, MachineID: machine, Action: wire.OrganizationDesktopAction,
		DataRulesCapability: wire.OrganizationDataRulesCapability}
	assert := func(p passkeyBrowserOptions) string {
		return first.response(p.Options.PublicKey.Challenge, fixturePasskeyRP, fixturePasskeyOrigin, owner.ID, false, 5)
	}
	anotherBrowser := newBrowser(f)
	anotherBrowser.origin = fixturePasskeyOrigin
	anotherBrowser.login(owner.Username, syntheticPass, nextTOTP())
	wrongSession := maps.Clone(form)
	wrongSession.Set("csrf", hidden(t, anotherBrowser.get(path, http.StatusOK).body, "csrf"))
	pending = start(b, path, form)
	otherForm := organizationForm(t, b.get(otherPath, http.StatusOK).body, "verify-desktop")
	otherForm.Set("viewerDevice", viewer.Device.UUID)
	otherForm.Set("targetMachine", otherMachine)
	finish(b, otherPath, otherForm, pending, assert(pending), http.StatusForbidden)
	pending = start(b, path, form)
	proof := assert(pending)
	finish(anotherBrowser, path, wrongSession, pending, proof, http.StatusForbidden)
	switched := maps.Clone(form)
	switched.Set("viewerDevice", replacement.Device.UUID)
	finish(b, path, switched, pending, proof, http.StatusForbidden)
	finish(b, path, form, pending, proof, http.StatusForbidden)
	fail(t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeDenied)
	fail(t, replacement, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeDenied)

	for _, tc := range []struct {
		name, rp, origin, handle string
		flags                    byte
		wrongSigner              bool
	}{
		{"origin", fixturePasskeyRP, "https://other.example.test:8443", owner.ID, 5, false},
		{"rp", "other.example.test", fixturePasskeyOrigin, owner.ID, 5, false},
		{"user", fixturePasskeyRP, fixturePasskeyOrigin, other.ID, 5, false},
		{"uv", fixturePasskeyRP, fixturePasskeyOrigin, owner.ID, 1, false},
		{"presence", fixturePasskeyRP, fixturePasskeyOrigin, owner.ID, 4, false},
		{"signature", fixturePasskeyRP, fixturePasskeyOrigin, owner.ID, 5, true},
	} {
		t.Logf("rejecting assertion with invalid %s", tc.name)
		pending := start(b, path, form)
		signer := first
		if tc.wrongSigner {
			signer = newTestPasskey(t)
			signer.id = first.id
		}
		proof := signer.response(pending.Options.PublicKey.Challenge, tc.rp, tc.origin, tc.handle, false, tc.flags)
		finish(b, path, form, pending, proof, http.StatusForbidden)
	}
	originalViewer := form.Get("viewerDevice")
	form.Set("viewerDevice", outsider.Device.UUID)
	form.Set("action", "passkey-start")
	b.post(path, form, wire.CodeDeviceRevoked.HTTPStatus())
	form.Set("viewerDevice", originalViewer)
	b.origin = "https://other.example.test:8443"
	b.post(path, form, http.StatusForbidden)
	b.origin = fixturePasskeyOrigin

	pending = start(b, path, form)
	f.now.Add(int64((2 * time.Minute) / time.Second))
	finish(b, path, form, pending, assert(pending), http.StatusForbidden)
	pending = start(b, path, form)
	proof = assert(pending)
	finish(b, path, form, pending, proof, http.StatusOK)
	finish(b, path, form, pending, proof, http.StatusForbidden)
	grant := signed[wire.OrganizationGrant](t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, http.StatusOK)
	fail(t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeDenied)
	fail(t, replacement, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeDenied)

	check := wire.OrganizationGrantCheck{Action: wire.OrganizationDesktopAction, Token: grant.Token, SubjectAccount: owner.ID,
		SubjectDevice: viewer.Device.UUID, PolicyCapability: wire.OrganizationPolicyCapability, DataRulesCapability: wire.OrganizationDataRulesCapability}
	signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath, check, http.StatusOK)

	pending = start(b, path, form)
	body = b.get(securityPath, http.StatusOK).body
	b.post(securityPath, url.Values{"csrf": {hidden(t, body, "csrf")}, "passkeyID": {hidden(t, body, "passkeyID")},
		"action": {"revoke-passkey"}, "totp": {nextTOTP()}}, http.StatusSeeOther)
	finish(b, path, form, pending, assert(pending), http.StatusForbidden)
	fail(t, host, http.MethodPost, wire.OrganizationGrantCheckPath, check, wire.CodeDenied)

	second := newTestPasskey(t)
	enroll.Set("passkeyLabel", "Fixture replacement key")
	enroll.Set("totp", nextTOTP())
	pending = start(b, securityPath, enroll)
	finish(b, securityPath, enroll, pending, second.response(pending.Options.PublicKey.Challenge, fixturePasskeyRP, fixturePasskeyOrigin, "", true, 5), http.StatusOK)
	form.Set("viewerDevice", replacement.Device.UUID)
	pending = start(b, path, form)
	newProof := func() string {
		return second.response(pending.Options.PublicKey.Challenge, fixturePasskeyRP, fixturePasskeyOrigin, owner.ID, false, 5)
	}
	finish(b, path, form, pending, newProof(), http.StatusOK)
	signed[wire.OrganizationGrant](t, replacement, http.MethodPost, wire.OrganizationGrantIssuePath, issue, http.StatusOK)

	pending = start(b, path, form)
	save(false)
	finish(b, path, form, pending, newProof(), http.StatusForbidden)
	save(true)
	pending = start(b, path, form)
	finish(b, path, form, pending, newProof(), http.StatusOK)
	pending = start(b, path, form)
	if err := f.service.Accounts.SetDisabled(t.Context(), owner.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	b.get(securityPath, http.StatusSeeOther)
	if err := f.service.Accounts.SetDisabled(t.Context(), owner.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	finish(b, path, form, pending, newProof(), http.StatusForbidden)
	fail(t, replacement, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeDenied)
	pending = start(b, path, form)
	finish(b, path, form, pending, newProof(), http.StatusOK)

	recovered := newBrowser(f)
	recovered.origin = fixturePasskeyOrigin
	recovered.login(owner.Username, syntheticPass, recovery[0])
	body = recovered.get(path, http.StatusOK).body
	totp := organizationForm(t, body, "verify-desktop")
	totp.Set("targetMachine", machine)
	totp.Set("viewerDevice", viewer.Device.UUID)
	totp.Set("totp", nextTOTP())
	recovered.post(path, totp, http.StatusSeeOther)

	idlePolicy := organizationForm(t, b.get(path, http.StatusOK).body, "save-data-rules")
	idlePolicy.Set("idleLockSeconds", "15")
	idlePolicy.Set("allowPasskey", "on")
	idlePolicy.Set("totp", nextTOTP())
	b.post(path, idlePolicy, http.StatusSeeOther)
	fail(t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, wire.CodeOrganizationPolicyUnsupported)
	issue.IdleLockCapability = wire.OrganizationIdleLockCapability

	claimSession := func() wire.OrganizationGrantCheck {
		t.Helper()
		grant := signed[wire.OrganizationGrant](t, viewer, http.MethodPost, wire.OrganizationGrantIssuePath, issue, http.StatusOK)
		claim := wire.OrganizationGrantCheck{Action: wire.OrganizationDesktopAction, Token: grant.Token, SubjectAccount: owner.ID,
			SubjectDevice: viewer.Device.UUID, PolicyCapability: wire.OrganizationPolicyCapability,
			DataRulesCapability: wire.OrganizationDataRulesCapability}
		fail(t, host, http.MethodPost, wire.OrganizationGrantCheckPath, claim, wire.CodeOrganizationPolicyUnsupported)
		claim.IdleLockCapability = wire.OrganizationIdleLockCapability
		lease := signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath, claim, http.StatusOK)
		if lease.Policy.DataRules.IdleLockSeconds != 15 {
			t.Fatal("managed host was not sent the effective idle timeout")
		}
		return wire.OrganizationGrantCheck{ID: grant.ID, Action: claim.Action, PolicyCapability: claim.PolicyCapability,
			DataRulesCapability: claim.DataRulesCapability, IdleLockCapability: claim.IdleLockCapability}
	}
	lockSession := func() (wire.OrganizationGrantCheck, url.Values) {
		t.Helper()
		poll := claimSession()
		f.now.Add(15)
		challenge, err := auth.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		poll.IdleChallenge = challenge
		locked := signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath, poll, http.StatusOK)
		if locked.IdleVerified || locked.IdleRecovery == nil || locked.IdleRecovery.Challenge != challenge || locked.IdleRecovery.ViewerDevice != viewer.Device.UUID {
			t.Fatalf("unexpected idle recovery state: %+v", locked)
		}
		recoveryParams := url.Values{"idleGrant": {poll.ID}, "idleChallenge": {challenge}, "viewerDevice": {viewer.Device.UUID},
			"targetMachine": {machine}}
		body := b.get(path+"&"+recoveryParams.Encode(), http.StatusOK).body
		if !strings.Contains(body, `name="idleChallenge" value="`+challenge+`"`) {
			t.Fatal("recovery form was not prefilled")
		}
		recoveryParams.Set("csrf", hidden(t, body, "csrf"))
		return poll, recoveryParams
	}
	assertLocked := func(poll wire.OrganizationGrantCheck, verified bool) {
		t.Helper()
		lease := signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath, poll, http.StatusOK)
		if lease.IdleVerified != verified {
			t.Fatalf("idle approval = %t, want %t", lease.IdleVerified, verified)
		}
	}

	firstWindow, firstForm := lockSession()
	secondWindow, secondForm := lockSession()
	pending = start(b, path, firstForm)
	b.post(path, url.Values{"csrf": firstForm["csrf"], "action": {"passkey-cancel"}, "challengeID": {pending.ID}}, http.StatusOK)
	finish(b, path, firstForm, pending, newProof(), http.StatusForbidden)
	assertLocked(firstWindow, false)

	pending = start(b, path, firstForm)
	otherDevice := maps.Clone(firstForm)
	otherDevice.Set("viewerDevice", replacement.Device.UUID)
	finish(b, path, otherDevice, pending, newProof(), http.StatusForbidden)
	pending = start(b, path, firstForm)
	finish(b, path, secondForm, pending, newProof(), http.StatusForbidden)
	assertLocked(firstWindow, false)
	assertLocked(secondWindow, false)

	if binary := os.Getenv("QUIETDESK_IDLE_NATIVE_MEDIA"); binary != "" {
		for _, method := range []string{"TOTP", "software passkey"} {
			t.Logf("Native idle recovery with %s", method)
			poll := claimSession()
			runNativeIdleProof(t, binary, poll.ID, func(root, challenge string) {
				poll.IdleChallenge = challenge
				f.now.Add(15)
				locked := signed[wire.OrganizationGrantLease](t, host, http.MethodPost, wire.OrganizationGrantCheckPath, poll, http.StatusOK)
				if locked.IdleVerified || locked.IdleRecovery == nil || locked.IdleRecovery.GrantID != poll.ID || locked.IdleRecovery.Challenge != challenge {
					t.Fatal("Signed grant check did not return the native host's recovery challenge")
				}
				writeIdleNativeSignal(t, root, "recovery", locked.IdleRecovery)
			}, func() {
				proof := url.Values{"idleGrant": {poll.ID}, "idleChallenge": {poll.IdleChallenge}, "viewerDevice": {viewer.Device.UUID},
					"targetMachine": {machine}, "action": {"verify-desktop"}}
				page := b.get(path+"&"+proof.Encode(), http.StatusOK).body
				proof.Set("csrf", hidden(t, page, "csrf"))
				if method == "TOTP" {
					proof.Set("totp", nextTOTP())
					b.post(path, proof, http.StatusSeeOther)
				} else {
					pending = start(b, path, proof)
					finish(b, path, proof, pending, newProof(), http.StatusOK)
				}
				assertLocked(poll, true)
				assertLocked(poll, false)
			})
		}
	}

	pending = start(b, path, firstForm)
	finish(b, path, firstForm, pending, newProof(), http.StatusOK)
	assertLocked(secondWindow, false)
	assertLocked(firstWindow, true)
	assertLocked(firstWindow, false)

	secondForm.Set("action", "verify-desktop")
	secondForm.Set("totp", nextTOTP())
	b.post(path, secondForm, http.StatusSeeOther)
	assertLocked(secondWindow, true)
	assertLocked(secondWindow, false)

	revoking, revokedForm := lockSession()
	pending = start(b, path, revokedForm)
	finish(b, path, revokedForm, pending, newProof(), http.StatusOK)
	signed[wire.EmptyRequest](t, host, http.MethodPost, wire.OrganizationGrantRevokePath,
		wire.OrganizationGrantRevoke{ID: revoking.ID, OrganizationID: org}, http.StatusOK)
	fail(t, host, http.MethodPost, wire.OrganizationGrantCheckPath, revoking, wire.CodeDenied)

	disconnected, disconnectedForm := lockSession()
	pending = start(b, path, disconnectedForm)
	signed[wire.EmptyRequest](t, host, http.MethodPost, wire.OrganizationGrantEndPath, wire.OrganizationGrantEnd{ID: disconnected.ID}, http.StatusOK)
	finish(b, path, disconnectedForm, pending, newProof(), http.StatusForbidden)
	fail(t, host, http.MethodPost, wire.OrganizationGrantCheckPath, disconnected, wire.CodeDenied)

	revised, revisedForm := lockSession()
	pending = start(b, path, revisedForm)
	save(false)
	finish(b, path, revisedForm, pending, newProof(), http.StatusForbidden)
	fail(t, host, http.MethodPost, wire.OrganizationGrantCheckPath, revised, wire.CodeDenied)

	if err := f.service.Accounts.Delete(t.Context(), owner.ID, ""); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := f.db.QueryRow("SELECT count(*) FROM account_passkeys WHERE account_id=?", owner.ID).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("account deletion retained credentials: count=%d, error=%v", remaining, err)
	}
}

func writeIdleNativeSignal(t *testing.T, root, name string, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(root, name+".tmp")
	if err := os.WriteFile(tmp, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(root, name)); err != nil {
		t.Fatal(err)
	}
}

func runNativeIdleProof(t *testing.T, binary, grant string, challenge func(root, id string), verify func()) {
	t.Helper()
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, binary, "--match", "Managed idle")
	cmd.Env = append(os.Environ(), "QUIETDESK_IDLE_PROOF_ROOT="+root)
	out, err := os.Create(filepath.Join(root, "native.log"))
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait(); close(done) }()
	defer func() {
		cancel()
		<-done
		log, _ := os.ReadFile(out.Name())
		t.Logf("Native media:\n%s", log)
	}()
	wait := func(name string) []byte {
		t.Helper()
		for {
			data, err := os.ReadFile(filepath.Join(root, name))
			if err == nil {
				return data
			}
			if !os.IsNotExist(err) {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				t.Fatalf("native media exited before %s: %v", name, err)
			case <-ctx.Done():
				t.Fatalf("native media did not signal %s: %v", name, ctx.Err())
			case <-time.After(20 * time.Millisecond):
			}
		}
	}
	challenge(root, string(wait("challenge")))
	wait("recovery-received")
	verify()
	writeIdleNativeSignal(t, root, "verified", grant)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
