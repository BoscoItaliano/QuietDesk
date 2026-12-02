package server

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/keys"
	"quietdesk/server/internal/mail"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/store"
	"quietdesk/server/internal/testclient"
)

const syntheticPass = "fixture account password 27"
const changedPass = "fixture rotated password 73"

type testMailbox struct {
	mu       sync.Mutex
	messages map[string]string
}

func (*testMailbox) Available() bool { return true }

func (m *testMailbox) Send(_ context.Context, to string, purpose mail.Purpose, code string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.messages[to+"/"+string(purpose)] = code
	return nil
}

func (m *testMailbox) last(to string, purpose mail.Purpose) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.messages[to+"/"+string(purpose)]
}

func (m *testMailbox) wait(t *testing.T, to string, purpose mail.Purpose) string {
	t.Helper()
	for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); {
		if got := m.last(to, purpose); got != "" {
			return got
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("mail delivery did not complete")
	return ""
}

type testLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *testLog) Write(data []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(data)
}

func (l *testLog) output() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type fixture struct {
	t       *testing.T
	db      *sql.DB
	test    *httptest.Server
	now     atomic.Int64
	ring    keys.Ring
	issuer  string
	service *Services
	mail    *testMailbox
	logs    *testLog
}

func newFixture(t *testing.T, withMail bool) *fixture {
	return newFixtureWithOptions(t, withMail, nil)
}

func newFixtureWithOptions(t *testing.T, withMail bool, configure func(*fixture, *Options)) *fixture {
	t.Helper()
	db, err := store.Open(t.Context(), t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	private := sha256.Sum256([]byte("Synthetic WP03 unit test encryption seed"))
	cipher, err := secret.New(private)
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{t: t, db: db, logs: &testLog{}}
	f.now.Store(1764460800)
	f.ring = keys.Ring{DB: db, Cipher: cipher, Clock: clock.Func(f.clock)}
	f.issuer, err = f.ring.Initialize(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	f.update(func(settings *config.Settings) {
		settings.POWBits = 8
		settings.Limits.LoginIP.Count = 100
	})
	f.test = httptest.NewUnstartedServer(nil)
	logger := slog.New(slog.NewJSONHandler(f.logs, &slog.HandlerOptions{
		Level: slog.LevelDebug,
		ReplaceAttr: func(_ []string, attr slog.Attr) slog.Attr {
			if attr.Key == "time" || attr.Key == "elapsed" {
				return slog.Attr{}
			}
			return attr
		},
	}))
	options := Options{ServerID: f.issuer, Name: "Fixture", Version: "0.1.0",
		PublicURL: "http://" + f.test.Listener.Addr().String(), CertSHA256: strings.Repeat("a", 64),
		Mount: func(_ *http.ServeMux, service *Services) { f.service = service }}
	if withMail {
		f.mail = &testMailbox{messages: map[string]string{}}
		options.Mail = f.mail
	}
	if configure != nil {
		options.PublicURL = "https://" + f.test.Listener.Addr().String()
		configure(f, &options)
	}
	f.test.Config.Handler = httpx.Handler(Routes(db, f.ring, options, logger), httpx.ProxyPolicy{}, logger)
	if configure != nil {
		f.test.StartTLS()
	} else {
		f.test.Start()
	}
	t.Cleanup(f.test.Close)
	return f
}

func (f *fixture) clock() time.Time {
	if unix := f.now.Load(); unix != 0 {
		return time.Unix(unix, 0)
	}
	return time.Now()
}

func (f *fixture) update(change func(*config.Settings)) {
	f.t.Helper()
	if err := config.Update(f.t.Context(), f.db, func(settings *config.Settings) error {
		change(settings)
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) device() *testclient.Client {
	f.t.Helper()
	client, err := testclient.New(f.test.URL, f.test.Client(), f.clock)
	if err != nil {
		f.t.Fatal(err)
	}
	return client
}

func (f *fixture) create(username string) wire.AccountSummary {
	f.t.Helper()
	account, err := f.service.Accounts.CreateAdmin(f.t.Context(), accounts.NewAccount{Username: username, Password: syntheticPass})
	if err != nil {
		f.t.Fatal(err)
	}
	return account
}

func signed[R any](t *testing.T, client *testclient.Client, method, path string, body any, status int) R {
	t.Helper()
	response, err := client.Do(t.Context(), method, wire.APIPrefix+path, body)
	if err != nil {
		t.Fatal(err)
	}
	return decodeResponse[R](t, response, status)
}

func decodeResponse[R any](t *testing.T, response *http.Response, status int) R {
	t.Helper()
	defer response.Body.Close()
	var decoded R
	if response.StatusCode != status {
		var failure wire.ErrorResponse
		_ = json.NewDecoder(response.Body).Decode(&failure)
		t.Fatalf("want HTTP %d, got %d (%s)", status, response.StatusCode, failure.Error.Code)
	}
	if err := json.NewDecoder(response.Body).Decode(&decoded); err != nil {
		t.Fatal(err)
	}
	return decoded
}

func fail(t *testing.T, client *testclient.Client, method, path string, body any, code wire.ErrorCode) wire.ErrorResponse {
	t.Helper()
	result := signed[wire.ErrorResponse](t, client, method, path, body, code.HTTPStatus())
	if result.Error.Code != code {
		t.Fatalf("wanted %s, got %s", code, result.Error.Code)
	}
	return result
}

func (f *fixture) assertLogSafe(values ...string) {
	f.t.Helper()
	log := f.logs.output()
	if !strings.Contains(log, "HTTP request") {
		f.t.Fatal("the log verification received no HTTP records")
	}
	for _, value := range values {
		if value != "" && strings.Contains(log, value) {
			f.t.Fatal("request logging exposed synthetic sensitive data")
		}
	}
}

func (f *fixture) logIn(client *testclient.Client, username string) wire.LoginResponse {
	f.t.Helper()
	return signed[wire.LoginResponse](f.t, client, http.MethodPost, "/auth/login",
		wire.LoginRequest{Username: username, Password: syntheticPass, Device: client.Device}, http.StatusOK)
}

func nextProof(t *testing.T, failure wire.ErrorResponse) *wire.POWSolution {
	t.Helper()
	if failure.Challenge == nil {
		t.Fatal("the server did not send a new proof challenge")
	}
	solved, err := failure.Challenge.Solve(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return &solved
}

func TestPasswordLoginKeepsDeviceIdentityAndEnforcesSignedIngress(t *testing.T) {
	f := newFixture(t, false)
	firstAccount, second := f.create("fixture-alice"), f.create("fixture-bob")
	device, other := f.device(), f.device()
	login := f.logIn(device, firstAccount.Username)
	if login.Device.UUID != device.Device.UUID || !wire.ValidNID(login.Device.NID) || login.Account.ID != firstAccount.ID {
		t.Fatal("login did not enroll the requesting device")
	}
	certs, _, err := f.ring.PublicKeys(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	public, err := certs[0].PublicKey()
	if err != nil {
		t.Fatal(err)
	}
	claims, err := wire.VerifyCertificate(login.Cert, map[string]ed25519.PublicKey{certs[0].KID: public}, f.issuer, f.clock())
	if err != nil || claims.DeviceUUID != device.Device.UUID || claims.SignPub != device.Device.SignPub {
		t.Fatal("login did not issue the correct trusted device certificate")
	}
	if same := f.logIn(device, firstAccount.Username); same.Device.NID != login.Device.NID {
		t.Fatal("re-login changed a device ID")
	}
	conflict := f.device()
	conflict.Device.UUID = device.Device.UUID
	fail(t, conflict, http.MethodPost, "/auth/login", wire.LoginRequest{
		Username: firstAccount.Username, Password: syntheticPass, Device: conflict.Device}, wire.CodeDeviceConflict)
	fail(t, conflict, http.MethodPost, "/device/cert", wire.EmptyRequest{}, wire.CodeBadSignature)

	path := wire.APIPrefix + "/devices/" + device.Device.UUID
	tampered, err := device.Request(t.Context(), http.MethodPatch, path, wire.RenameDeviceRequest{Name: "Test-one"})
	if err != nil {
		t.Fatal(err)
	}
	changedBody := `{"name":"Test-two"}`
	tampered.Body = io.NopCloser(strings.NewReader(changedBody))
	tampered.ContentLength = int64(len(changedBody))
	altered, err := device.HTTP.Do(tampered)
	if err != nil {
		t.Fatal(err)
	}
	if failure := decodeResponse[wire.ErrorResponse](t, altered, http.StatusUnauthorized); failure.Error.Code != wire.CodeBadSignature {
		t.Fatal("HTTP ingress accepted modified signed JSON bytes")
	}

	request, err := device.Request(t.Context(), http.MethodPost, wire.APIPrefix+"/device/cert", wire.EmptyRequest{})
	if err != nil {
		t.Fatal(err)
	}
	response, err := device.HTTP.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	issued := decodeResponse[wire.CertificateResponse](t, response, http.StatusOK)
	if issued.Cert == "" || issued.CertExp != f.clock().Unix()+config.DefaultCertTTL {
		t.Fatal("certificate renewal did not return the configured expiry")
	}
	request.Body, err = request.GetBody()
	if err != nil {
		t.Fatal(err)
	}
	response, err = device.HTTP.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	replayed := decodeResponse[wire.ErrorResponse](t, response, http.StatusUnauthorized)
	if replayed.Error.Code != wire.CodeBadSignature {
		t.Fatal("server accepted a signed nonce twice")
	}
	skew := *device
	skew.Now = func() time.Time { return f.clock().Add(wire.RequestClockTolerance + time.Second) }
	skewed := fail(t, &skew, http.MethodPost, "/device/cert", wire.EmptyRequest{}, wire.CodeClockSkew)
	if skewed.ServerTime == nil || *skewed.ServerTime != f.clock().Unix() {
		t.Fatal("clock skew error did not include server time")
	}
	signed[wire.OKResponse](t, device, http.MethodPatch, "/devices/"+device.Device.UUID,
		wire.RenameDeviceRequest{Name: "Renamed test device"}, http.StatusOK)
	if same := f.logIn(device, firstAccount.Username); same.Device.Name != "Renamed test device" {
		t.Fatal("re-login restored the previous name")
	}
	f.logIn(other, firstAccount.Username)
	oldLink := signed[wire.EnrollmentTokenResponse](t, device, http.MethodPost, "/enroll/tokens", wire.EmptyRequest{}, http.StatusOK)
	if _, err := f.db.Exec("UPDATE devices SET last_seen_at=? WHERE uuid=?", f.clock().Unix(), device.Device.UUID); err != nil {
		t.Fatal(err)
	}
	if moved := f.logIn(device, second.Username); moved.Device.NID != login.Device.NID {
		t.Fatal("device changed ID after switching accounts")
	}
	var oldPresence sql.NullInt64
	if err := f.db.QueryRow("SELECT last_seen_at FROM devices WHERE uuid=?", device.Device.UUID).Scan(&oldPresence); err != nil ||
		oldPresence.Valid {
		t.Fatal("device inherited the previous account's presence")
	}
	scanner := f.device()
	fail(t, scanner, http.MethodPost, "/auth/enroll",
		wire.EnrollRequest{Token: oldLink.Token, Device: scanner.Device}, wire.CodeTokenInvalid)
	fail(t, other, http.MethodPatch, "/devices/"+device.Device.UUID, wire.RenameDeviceRequest{Name: "Cross account"}, wire.CodeNotFound)
	signed[wire.OKResponse](t, device, http.MethodDelete, "/devices/"+device.Device.UUID, nil, http.StatusOK)
	fail(t, device, http.MethodPost, "/device/cert", wire.EmptyRequest{}, wire.CodeDeviceRevoked)

	if _, err := f.db.Exec("UPDATE accounts SET max_devices=1 WHERE id=?", firstAccount.ID); err != nil {
		t.Fatal(err)
	}
	extra := f.device()
	fail(t, extra, http.MethodPost, "/auth/login",
		wire.LoginRequest{Username: firstAccount.Username, Password: syntheticPass, Device: extra.Device}, wire.CodeDeviceLimit)
	f.update(func(settings *config.Settings) { settings.Policy.MinClient["macos"] = "0.9.0" })
	fail(t, other, http.MethodPost, "/auth/login",
		wire.LoginRequest{Username: firstAccount.Username, Password: syntheticPass, Device: other.Device}, wire.CodeClientTooOld)
	f.assertLogSafe(syntheticPass, login.Cert, wire.EncodeB64U(device.Key))
}

func TestEnrollmentLinkIsBoundToOneEnrollmentTransaction(t *testing.T) {
	f := newFixture(t, false)
	account := f.create("fixture-links")
	approver, scanner := f.device(), f.device()
	f.logIn(approver, account.Username)
	token := signed[wire.EnrollmentTokenResponse](t, approver, http.MethodPost, "/enroll/tokens", wire.EmptyRequest{}, http.StatusOK)
	link, err := wire.ParseEnrollmentLink(token.Link, true)
	if err != nil || link.Token != token.Token || link.ServerURL != f.test.URL || link.CertSHA256 != strings.Repeat("a", 64) ||
		token.ExpiresAt != f.clock().Add(5*time.Minute).Unix() {
		t.Fatal("login link did not include its origin, expiry and pin")
	}
	staleClient := *scanner
	staleClient.Device.AppVersion = "0.7.9"
	f.update(func(settings *config.Settings) { settings.Policy.MinClient["macos"] = "0.8.0" })
	fail(t, &staleClient, http.MethodPost, "/auth/enroll",
		wire.EnrollRequest{Token: token.Token, Device: staleClient.Device}, wire.CodeClientTooOld)
	if _, err := f.db.Exec("UPDATE accounts SET max_devices=1 WHERE id=?", account.ID); err != nil {
		t.Fatal(err)
	}
	fail(t, scanner, http.MethodPost, "/auth/enroll",
		wire.EnrollRequest{Token: token.Token, Device: scanner.Device}, wire.CodeDeviceLimit)
	if _, err := f.db.Exec("UPDATE accounts SET max_devices=NULL WHERE id=?", account.ID); err != nil {
		t.Fatal(err)
	}
	attacker := f.device()
	attacker.Device.UUID = approver.Device.UUID
	fail(t, attacker, http.MethodPost, "/auth/enroll",
		wire.EnrollRequest{Token: token.Token, Device: attacker.Device}, wire.CodeDeviceConflict)
	candidates := []*testclient.Client{scanner, f.device()}
	requests := make([]*http.Request, 0, len(candidates))
	for _, candidate := range candidates {
		request, err := candidate.Request(t.Context(), http.MethodPost, wire.APIPrefix+"/auth/enroll",
			wire.EnrollRequest{Token: token.Token, Device: candidate.Device})
		if err != nil {
			t.Fatal(err)
		}
		requests = append(requests, request)
	}
	type outcome struct {
		reply *http.Response
		err   error
	}
	responses := make(chan outcome, len(requests))
	for i, request := range requests {
		go func(client *testclient.Client, request *http.Request) {
			reply, err := client.HTTP.Do(request)
			responses <- outcome{reply, err}
		}(candidates[i], request)
	}
	passed := 0
	for range requests {
		result := <-responses
		if result.err != nil {
			t.Fatal(result.err)
		}
		if result.reply.StatusCode == http.StatusOK {
			passed++
			reply := decodeResponse[wire.LoginResponse](t, result.reply, http.StatusOK)
			if reply.Account.ID != account.ID {
				t.Fatal("scanner enrolled into the wrong account")
			}
		} else if failure := decodeResponse[wire.ErrorResponse](t, result.reply, http.StatusGone); failure.Error.Code != wire.CodeTokenInvalid {
			t.Fatal("second redemption returned the wrong error")
		}
	}
	if passed != 1 {
		t.Fatalf("expected one redemption, got %d", passed)
	}
	web := signed[wire.WebLinkResponse](t, approver, http.MethodPost, "/web/link", wire.EmptyRequest{}, http.StatusOK)
	linkToken, ok := strings.CutPrefix(web.URL, f.test.URL+"/link/")
	if !ok || len(linkToken) != 43 || web.ExpiresAt != f.clock().Add(time.Minute).Unix() {
		t.Fatal("issued web token has an invalid path or lifetime")
	}
	var stored []byte
	if err := f.db.QueryRow("SELECT token_hash FROM web_links").Scan(&stored); err != nil || bytes.Equal(stored, []byte(linkToken)) || len(stored) != 32 {
		t.Fatal("web token was stored unprotected")
	}
	f.assertLogSafe(syntheticPass, token.Token, linkToken)
}

func TestDeviceCodePendingApprovalDenialAndExpiry(t *testing.T) {
	f := newFixture(t, false)
	owner := f.create("fixture-approver")
	approver := f.device()
	f.logIn(approver, owner.Username)
	next := f.device()
	path := "/auth/device-code"
	request := wire.DeviceCodeRequest{Device: next.Device}
	f.update(func(settings *config.Settings) { settings.Policy.MinClient["macos"] = "0.8.0" })
	old := *next
	old.Device.AppVersion = "0.7.9"
	fail(t, &old, http.MethodPost, path, wire.DeviceCodeRequest{Device: old.Device}, wire.CodeClientTooOld)
	challenge := fail(t, next, http.MethodPost, path, request, wire.CodePOWRequired)
	request.POW = &wire.POWSolution{ID: "expired", Nonce: "AAAAAAAAAAA"}
	fail(t, next, http.MethodPost, path, request, wire.CodePOWInvalid)
	request.POW = nextProof(t, challenge)
	code := signed[wire.DeviceCodeResponse](t, next, http.MethodPost, path, request, http.StatusOK)
	poll := wire.DeviceCodePollRequest{PollToken: code.PollToken}
	if pending := signed[wire.DeviceCodePendingResponse](t, next, http.MethodPost, path+"/poll", poll, http.StatusAccepted); pending.Status != "pending" {
		t.Fatal("unapproved device was not pending")
	}
	mismatched := f.device()
	mismatched.Device.UUID = next.Device.UUID
	fail(t, mismatched, http.MethodPost, path+"/poll", poll, wire.CodeBadSignature)
	route := "/enroll/device-code/" + strings.ReplaceAll(strings.ToLower(code.UserCode), "-", "")
	info := signed[wire.DeviceCodeInfoResponse](t, approver, http.MethodGet, route, nil, http.StatusOK)
	if info.Device.Name != next.Device.Name || info.Device.Platform != next.Device.Platform || info.Device.CreatedAt != f.clock().Unix() {
		t.Fatal("approval omitted expected device information")
	}
	signed[wire.OKResponse](t, approver, http.MethodPost, route+"/approve",
		wire.DeviceCodeApprovalRequest{Approve: true}, http.StatusOK)
	if _, err := f.db.Exec("UPDATE accounts SET max_devices=1 WHERE id=?", owner.ID); err != nil {
		t.Fatal(err)
	}
	fail(t, next, http.MethodPost, path+"/poll", poll, wire.CodeDeviceLimit)
	if _, err := f.db.Exec("UPDATE accounts SET max_devices=NULL WHERE id=?", owner.ID); err != nil {
		t.Fatal(err)
	}
	signed[wire.LoginResponse](t, next, http.MethodPost, path+"/poll", poll, http.StatusOK)
	fail(t, next, http.MethodPost, path+"/poll", poll, wire.CodeExpired)

	denied := f.device()
	codeDeny := issueCode(t, denied)
	signed[wire.OKResponse](t, approver, http.MethodPost, "/enroll/device-code/"+codeDeny.UserCode+"/approve",
		wire.DeviceCodeApprovalRequest{Approve: false}, http.StatusOK)
	fail(t, denied, http.MethodPost, path+"/poll", wire.DeviceCodePollRequest{PollToken: codeDeny.PollToken}, wire.CodeDenied)

	expiring := f.device()
	codeExpired := issueCode(t, expiring)
	f.now.Store(codeExpired.ExpiresAt)
	fail(t, expiring, http.MethodPost, path+"/poll", wire.DeviceCodePollRequest{PollToken: codeExpired.PollToken}, wire.CodeExpired)
	fail(t, approver, http.MethodGet, "/enroll/device-code/"+codeExpired.UserCode, nil, wire.CodeNotFound)
	f.assertLogSafe(code.UserCode, code.PollToken, codeDeny.UserCode, codeDeny.PollToken, codeExpired.PollToken)
}

func issueCode(t *testing.T, client *testclient.Client) wire.DeviceCodeResponse {
	t.Helper()
	request := wire.DeviceCodeRequest{Device: client.Device}
	request.POW = nextProof(t, fail(t, client, http.MethodPost, "/auth/device-code", request, wire.CodePOWRequired))
	return signed[wire.DeviceCodeResponse](t, client, http.MethodPost, "/auth/device-code", request, http.StatusOK)
}

func TestLoginFailureResponseAndExponentialBackoff(t *testing.T) {
	f := newFixture(t, false)
	account, client := f.create("fixture-backoff"), f.device()
	request := wire.LoginRequest{Username: "missing-user", Password: changedPass, Device: client.Device}
	unknown := fail(t, client, http.MethodPost, "/auth/login", request, wire.CodeInvalidCredentials)
	request.Username = account.Username
	known := fail(t, client, http.MethodPost, "/auth/login", request, wire.CodeInvalidCredentials)
	if unknown.Error != known.Error {
		t.Fatal("password failure revealed account presence")
	}
	for range 4 {
		request.POW = nil
		request.POW = nextProof(t, fail(t, client, http.MethodPost, "/auth/login", request, wire.CodePOWRequired))
		fail(t, client, http.MethodPost, "/auth/login", request, wire.CodeInvalidCredentials)
	}
	request.POW = nil
	first := fail(t, client, http.MethodPost, "/auth/login", request, wire.CodeRateLimited)
	if first.Error.RetryAfter != 1 {
		t.Fatal("first backoff did not last one second")
	}
	f.now.Add(1)
	request.POW = nextProof(t, fail(t, client, http.MethodPost, "/auth/login", request, wire.CodePOWRequired))
	fail(t, client, http.MethodPost, "/auth/login", request, wire.CodeInvalidCredentials)
	second := fail(t, client, http.MethodPost, "/auth/login", request, wire.CodeRateLimited)
	if second.Error.RetryAfter != 2 {
		t.Fatal("second backoff did not double")
	}
}

func TestRejectedBootstrapRequestDoesNotReserveANonce(t *testing.T) {
	f := newFixture(t, false)
	f.update(func(settings *config.Settings) { settings.Limits.LoginIP.Count = 1 })
	first, second := f.device(), f.device()
	fail(t, first, http.MethodPost, "/auth/login", wire.LoginRequest{
		Username: "first-fixture", Password: syntheticPass, Device: first.Device}, wire.CodeInvalidCredentials)
	request, err := second.Request(t.Context(), http.MethodPost, wire.APIPrefix+"/auth/login",
		wire.LoginRequest{Username: "second-fixture", Password: syntheticPass, Device: second.Device})
	if err != nil {
		t.Fatal(err)
	}
	response, err := second.HTTP.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	if failure := decodeResponse[wire.ErrorResponse](t, response, http.StatusTooManyRequests); failure.Error.Code != wire.CodeRateLimited {
		t.Fatal("bootstrap ingress did not reject the request at the IP limit")
	}
	f.now.Add(60)
	request.Body, err = request.GetBody()
	if err != nil {
		t.Fatal(err)
	}
	response, err = second.HTTP.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	if failure := decodeResponse[wire.ErrorResponse](t, response, http.StatusUnauthorized); failure.Error.Code != wire.CodeInvalidCredentials {
		t.Fatal("rate-limited bootstrap request reserved its nonce")
	}
}

func TestTOTPAndRecoveryCodeAreSingleUse(t *testing.T) {
	f := newFixture(t, false)
	account, client := f.create("fixture-factor"), f.device()
	secretText, err := auth.NewTOTPSecret()
	if err != nil {
		t.Fatal(err)
	}
	secretBytes, err := auth.DecodeTOTPSecret(secretText)
	if err != nil {
		t.Fatal(err)
	}
	activation := auth.TOTPAt(secretBytes, f.clock())
	recovery, err := f.service.Accounts.EnableTOTP(t.Context(), account.ID, secretText, activation)
	if err != nil || len(recovery) != 10 {
		t.Fatal("two-step verification did not issue ten recovery codes")
	}
	request := wire.LoginRequest{Username: account.Username, Password: syntheticPass, Device: client.Device}
	fail(t, client, http.MethodPost, "/auth/login", request, wire.CodeTOTPRequired)
	f.now.Add(auth.TOTPPeriod)
	code := auth.TOTPAt(secretBytes, f.clock())
	request.TOTP = code
	signed[wire.LoginResponse](t, client, http.MethodPost, "/auth/login", request, http.StatusOK)
	fail(t, client, http.MethodPost, "/auth/login", request, wire.CodeTOTPInvalid)
	request.TOTP = recovery[0]
	request.POW = nextProof(t, fail(t, client, http.MethodPost, "/auth/login", request, wire.CodePOWRequired))
	signed[wire.LoginResponse](t, client, http.MethodPost, "/auth/login", request, http.StatusOK)
	request.POW = nil
	fail(t, client, http.MethodPost, "/auth/login", request, wire.CodeTOTPInvalid)
	f.assertLogSafe(syntheticPass, secretText, code, recovery[0])
}

func TestAccountEmailPoliciesAndPasswordRevocation(t *testing.T) {
	f := newFixture(t, true)
	email := "wp03-fixture@example.test"
	input := accounts.Registration{NewAccount: accounts.NewAccount{Username: "email-fixture", Email: email, Password: syntheticPass}, IP: "127.0.0.1"}
	if _, err := f.service.Accounts.Register(t.Context(), input); !isCode(err, wire.CodeNotAllowed) {
		t.Fatal("closed registration did not reject public signup")
	}
	f.update(func(settings *config.Settings) { settings.Registration = wire.RegistrationOpen })
	input.POW = serviceProof(t, f.service.Proofs, wire.POWRegister)
	account, err := f.service.Accounts.Register(t.Context(), input)
	if err != nil {
		t.Fatal(err)
	}
	client := f.device()
	fail(t, client, http.MethodPost, "/auth/login",
		wire.LoginRequest{Username: account.Username, Password: syntheticPass, Device: client.Device}, wire.CodeEmailUnverified)
	if err := f.service.Accounts.SetDisabled(t.Context(), account.ID, true, input.IP); err != nil {
		t.Fatal(err)
	}
	if err := f.service.Accounts.SetDisabled(t.Context(), account.ID, false, input.IP); err != nil {
		t.Fatal(err)
	}
	remaining, err := f.service.Accounts.Get(t.Context(), account.ID)
	if err != nil || remaining.Status != "pending" {
		t.Fatal("re-enabling an unverified account bypassed email verification")
	}
	firstCode := f.mail.last(email, mail.Verify)
	badCode := "000000"
	if badCode == firstCode {
		badCode = "111111"
	}
	for range 5 {
		if err := f.service.Accounts.VerifyEmail(t.Context(), email, badCode); !isCode(err, wire.CodeTokenInvalid) {
			t.Fatal("email verification accepted an incorrect code")
		}
	}
	if err := f.service.Accounts.VerifyEmail(t.Context(), email, firstCode); !isCode(err, wire.CodeTokenInvalid) {
		t.Fatal("verification code survived five failures")
	}
	if err := f.service.Accounts.RequestEmailCode(t.Context(), email, mail.Verify, nil, input.IP); err != nil {
		t.Fatal(err)
	}
	secondCode := f.mail.last(email, mail.Verify)
	if err := f.service.Accounts.VerifyEmail(t.Context(), email, secondCode); err != nil {
		t.Fatal(err)
	}
	login := f.logIn(client, email)
	if login.Account.ID != account.ID {
		t.Fatal("verified email login did not use the correct account")
	}
	f.seedWebSession(account.ID)
	if err := f.service.Accounts.SetDisabled(t.Context(), account.ID, true, input.IP); err != nil {
		t.Fatal(err)
	}
	fail(t, client, http.MethodPost, "/auth/login",
		wire.LoginRequest{Username: account.Username, Password: syntheticPass, Device: client.Device}, wire.CodeAccountDisabled)
	fail(t, client, http.MethodPost, "/device/cert", wire.EmptyRequest{}, wire.CodeAccountDisabled)
	if err := f.service.Accounts.SetDisabled(t.Context(), account.ID, false, input.IP); err != nil {
		t.Fatal(err)
	}
	signed[wire.CertificateResponse](t, client, http.MethodPost, "/device/cert", wire.EmptyRequest{}, http.StatusOK)
	if err := f.service.Accounts.ChangePassword(t.Context(), account.ID, syntheticPass, changedPass, input.IP); err != nil {
		t.Fatal(err)
	}
	f.assertSignedOut(account.ID, client)
	signed[wire.LoginResponse](t, client, http.MethodPost, "/auth/login",
		wire.LoginRequest{Username: account.Username, Password: changedPass, Device: client.Device}, http.StatusOK)
	f.seedWebSession(account.ID)
	if err := f.service.Accounts.RequestEmailCode(t.Context(), email, mail.Reset,
		serviceProof(t, f.service.Proofs, wire.POWForgot), input.IP); err != nil {
		t.Fatal(err)
	}
	resetCode := f.mail.wait(t, email, mail.Reset)
	if err := f.service.Accounts.ResetPassword(t.Context(), email, resetCode, syntheticPass, input.IP); err != nil {
		t.Fatal(err)
	}
	f.assertSignedOut(account.ID, client)
	if err := f.service.Accounts.ResetPassword(t.Context(), email, resetCode, changedPass, input.IP); !isCode(err, wire.CodeTokenInvalid) {
		t.Fatal("reset code was reused")
	}
	f.assertLogSafe(syntheticPass, changedPass, firstCode, secondCode, resetCode)
}

func (f *fixture) seedWebSession(accountID string) {
	f.t.Helper()
	if _, err := f.db.Exec(`INSERT INTO web_sessions(id_hash,account_id,csrf,created_at,last_seen_at,expires_at,ip,user_agent)
		VALUES(X'01',?,'csrf fixture',?,?,?,'127.0.0.1','fixture')`,
		accountID, f.clock().Unix(), f.clock().Unix(), f.clock().Add(time.Hour).Unix()); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) assertSignedOut(accountID string, client *testclient.Client) {
	f.t.Helper()
	fail(f.t, client, http.MethodPost, "/device/cert", wire.EmptyRequest{}, wire.CodeDeviceRevoked)
	var webSessions int
	if err := f.db.QueryRow("SELECT COUNT(*) FROM web_sessions WHERE account_id=?", accountID).Scan(&webSessions); err != nil || webSessions != 0 {
		f.t.Fatal("web sessions were not revoked")
	}
}

func TestExplicitProofEndpointAndInviteUse(t *testing.T) {
	f := newFixture(t, true)
	admin := f.create("fixture-admin")
	f.update(func(settings *config.Settings) { settings.Registration = wire.RegistrationInvite })
	invite, err := f.service.Accounts.CreateInvite(t.Context(), admin.ID, 1, f.clock().Add(time.Hour), "")
	if err != nil {
		t.Fatal(err)
	}
	body := strings.NewReader(`{"purpose":"register"}`)
	response, err := f.test.Client().Post(f.test.URL+wire.APIPrefix+"/pow/challenge", "application/json", body)
	if err != nil {
		t.Fatal(err)
	}
	challenge := decodeResponse[wire.POWChallenge](t, response, http.StatusOK)
	solution, err := challenge.Solve(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	input := accounts.Registration{NewAccount: accounts.NewAccount{Username: "fixture-invite",
		Email: "invite-fixture@example.test", Password: syntheticPass}, Invite: invite, POW: &solution, IP: "127.0.0.1"}
	if _, err := f.service.Accounts.Register(t.Context(), input); err != nil {
		t.Fatal(err)
	}
	input.Username, input.Email = "fixture-invite-two", "invite-other@example.test"
	if _, err := f.service.Accounts.Register(t.Context(), input); !isCode(err, wire.CodePOWRequired) {
		t.Fatal("registration reused a solved proof")
	}
	input.POW = serviceProof(t, f.service.Proofs, wire.POWRegister)
	if _, err := f.service.Accounts.Register(t.Context(), input); !isCode(err, wire.CodeTokenInvalid) {
		t.Fatal("registration reused an exhausted invite")
	}
	f.assertLogSafe(invite, f.mail.last("invite-fixture@example.test", mail.Verify))
}

func TestUnconfiguredMailLogsOnlyPurpose(t *testing.T) {
	f := newFixture(t, false)
	f.update(func(settings *config.Settings) { settings.Registration = wire.RegistrationOpen })
	email := "logging-fixture@example.test"
	if _, err := f.service.Accounts.Register(t.Context(), accounts.Registration{NewAccount: accounts.NewAccount{
		Username: "logging-fixture", Email: email, Password: syntheticPass}}); !isCode(err, wire.CodeUnavailable) {
		t.Fatal("registration exposed an unavailable mail path")
	}
	if !strings.Contains(f.logs.output(), "email service unavailable") || strings.Contains(f.logs.output(), email) ||
		strings.Contains(f.logs.output(), syntheticPass) {
		t.Fatal("unconfigured mail logged sensitive content or omitted service status")
	}
}

func serviceProof(t *testing.T, proofs *auth.Proofs, purpose wire.POWPurpose) *wire.POWSolution {
	t.Helper()
	challenge, err := proofs.New(purpose, 8)
	if err != nil {
		t.Fatal(err)
	}
	solution, err := challenge.Solve(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return &solution
}

func isCode(err error, code wire.ErrorCode) bool {
	var failure auth.Failure
	return errors.As(err, &failure) && failure.Response.Error.Code == code
}
