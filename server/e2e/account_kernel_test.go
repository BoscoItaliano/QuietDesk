package e2e

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/kernel/nodetest"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/clock"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/httpx"
	"quietdesk/server/internal/keys"
	"quietdesk/server/internal/secret"
	"quietdesk/server/internal/server"
	"quietdesk/server/internal/store"
)

const password = "synthetic kernel fixture pass"
const replacement = "synthetic kernel rotated pass"

type logBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *logBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(data)
}

func (b *logBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type quickPoll struct{}

func (quickPoll) Now() time.Time { return time.Now() }
func (quickPoll) After(delay time.Duration) <-chan time.Time {
	if delay >= time.Second && delay <= 30*time.Second {
		delay = 25 * time.Millisecond
	}
	return time.After(delay)
}

type fixture struct {
	service *server.Services
	http    *httptest.Server
	db      *sql.DB
	url     string
	logs    *logBuffer
	ring    keys.Ring
	issuer  string
}

func runServer(t *testing.T) fixture {
	t.Helper()
	return runAccountFixture(t, nil)
}

func pinnedAccountFixture(t *testing.T, wrap ...func(http.Handler) http.Handler) (fixture, string) {
	t.Helper()
	source := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	certificate := source.TLS.Certificates[0]
	source.Close()
	f := runAccountFixture(t, &certificate, wrap...)
	fingerprint := sha256.Sum256(certificate.Certificate[0])
	return f, hex.EncodeToString(fingerprint[:])
}

func runAccountFixture(t *testing.T, certificate *tls.Certificate, wrap ...func(http.Handler) http.Handler) fixture {
	t.Helper()
	database, err := store.Open(t.Context(), t.TempDir(), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	var master [32]byte
	if _, err := rand.Read(master[:]); err != nil {
		t.Fatal(err)
	}
	protected, err := secret.New(master)
	if err != nil {
		t.Fatal(err)
	}
	clear(master[:])
	ring := keys.Ring{DB: database, Cipher: protected, Clock: clock.Func(time.Now)}
	id, err := ring.Initialize(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := config.Update(t.Context(), database, func(s *config.Settings) error {
		s.POWBits = wire.MinPOWBits
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	logs := &logBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, nil))
	test := httptest.NewUnstartedServer(nil)
	scheme, fingerprint := "http", ""
	if certificate != nil {
		test.TLS = &tls.Config{Certificates: []tls.Certificate{*certificate}, MinVersion: tls.VersionTLS12}
		hash := sha256.Sum256(certificate.Certificate[0])
		scheme, fingerprint = "https", hex.EncodeToString(hash[:])
	}
	lifecycle, stop := context.WithCancel(t.Context())
	f := fixture{http: test, db: database, url: scheme + "://" + test.Listener.Addr().String(), logs: logs, ring: ring, issuer: id}
	options := server.Options{ServerID: id, Name: "QuietDesk fixture", Version: "0.1.0", PublicURL: f.url,
		CertSHA256: fingerprint,
		Lifecycle:  lifecycle, Mount: func(_ *http.ServeMux, svc *server.Services) { f.service = svc }}
	test.Config.Handler = httpx.Handler(server.Routes(database, ring, options, logger), httpx.ProxyPolicy{}, logger)
	for _, middleware := range wrap {
		test.Config.Handler = middleware(test.Config.Handler)
	}
	if certificate == nil {
		test.Start()
	} else {
		test.StartTLS()
	}
	t.Cleanup(test.Close)
	t.Cleanup(stop)
	return f
}

type installation struct {
	*kernel.Kernel
	opts kernel.Options
}

func openKernel(t *testing.T, serverURL, name string, caps ...string) installation {
	t.Helper()
	return openKernelWithClock(t, serverURL, name, quickPoll{}, caps...)
}

func openKernelWithClock(t *testing.T, serverURL, name string, clock kernel.Clock, caps ...string) installation {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	options := kernel.Options{StateDir: filepath.Join(t.TempDir(), "account"), StorageKey: key, Foreground: true,
		DefaultServer: serverURL, AllowLoopbackHTTP: true, Clock: clock,
		Device: kernel.DeviceMetadata{Name: name, Platform: "macos", Model: "Fixture", AppVersion: "0.8.0",
			OSVersion: "14", Caps: append([]string{"host", "viewer", "qdax1", "scope-full1"}, caps...)}}
	k, err := kernel.Open(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(k.Close)
	return installation{Kernel: k, opts: options}
}

func openRelayListKernel(t *testing.T, serverURL, name string, ip string) installation {
	t.Helper()
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	options := kernel.Options{StateDir: filepath.Join(t.TempDir(), "account"), StorageKey: key, Foreground: true,
		DefaultServer: serverURL, AllowLoopbackHTTP: true, Clock: quickPoll{}, Nodes: nodetest.New(ip),
		Device: kernel.DeviceMetadata{Name: name, Platform: "macos", Model: "Fixture", AppVersion: "0.8.0",
			OSVersion: "14", Caps: []string{"host", "viewer", "qdax1", "scope-full1"}}}
	k, err := kernel.Open(options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(k.Close)
	return installation{Kernel: k, opts: options}
}

func waitSnapshot(t *testing.T, target *kernel.Kernel, satisfied func(kernel.Snapshot) bool) kernel.Snapshot {
	t.Helper()
	return waitSnapshotWithin(t, target, 5*time.Second, satisfied)
}

func waitSnapshotWithin(t *testing.T, target *kernel.Kernel, timeout time.Duration, satisfied func(kernel.Snapshot) bool) kernel.Snapshot {
	t.Helper()
	for end := time.Now().Add(timeout); time.Now().Before(end); {
		snapshot := target.Snapshot()
		if satisfied(snapshot) {
			return snapshot
		}
		if snapshot.Phase == kernel.LoggedOut && snapshot.Login.Error != nil {
			t.Fatalf("login failed: %s", snapshot.Login.Error.Code)
		}
		time.Sleep(10 * time.Millisecond)
	}
	snapshot := target.Snapshot()
	t.Fatalf("account state did not synchronize: phase=%s reachability=%v directory=%d notices=%d",
		snapshot.Phase, snapshot.Server.Reachable, len(snapshot.Devices), len(snapshot.Notices))
	return kernel.Snapshot{}
}

func peerPresent(devices []kernel.PeerSnapshot, uuid, name, status string) bool {
	for _, peer := range devices {
		if peer.UUID == uuid && (name == "" || peer.Name == name) && (status == "" || peer.Status == status) {
			return true
		}
	}
	return false
}

func hasNotice(view kernel.Snapshot, kind string) bool {
	return slices.ContainsFunc(view.Notices, func(n kernel.Notice) bool { return n.Type == kind })
}

func TestRealAccountServerThreeLoginsDirectoryRevocationAndPasswordChange(t *testing.T) {
	f := runServer(t)
	user, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: "kernel-fixture", Password: password})
	if err != nil {
		t.Fatal(err)
	}
	first := openKernel(t, f.url, "First test device")
	if err := first.LoginPassword(kernel.PasswordLogin{Username: user.Username, Password: password}); err != nil {
		t.Fatal(err)
	}
	firstView := waitSnapshot(t, first.Kernel, func(s kernel.Snapshot) bool {
		return s.Phase == kernel.LoggedIn && len(s.Devices) == 1 && s.Server.Reachable
	})
	if err := first.SetHost(kernel.HostStatus{Sharing: true, Port: 5908, UDP: true, LAN: []string{"192.168.50.12"}}); err != nil {
		t.Fatal(err)
	}

	second := openKernel(t, "", "QR test device")
	link, err := first.CreateEnrollmentLink(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := second.LoginLink(link.Link); err != nil {
		t.Fatal(err)
	}
	secondView := waitSnapshot(t, second.Kernel, func(s kernel.Snapshot) bool {
		return s.Phase == kernel.LoggedIn && peerPresent(s.Devices, firstView.Device.UUID, "", "connectable")
	})
	if secondView.Account.ID != user.ID {
		t.Fatal("enrollment link chose the wrong account")
	}

	third := openKernel(t, f.url, "Device code test")
	deviceCode, err := third.LoginDeviceCode(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if third.Snapshot().Login.Stage != "deviceCode" {
		t.Fatal("pending device code omitted from the snapshot")
	}
	device, err := first.LookupEnrollment(t.Context(), deviceCode.UserCode)
	if err != nil || device.Device.Name != third.opts.Device.Name {
		t.Fatalf("device code could not be identified: %v", err)
	}
	if err := first.ApproveEnrollment(t.Context(), deviceCode.UserCode, true); err != nil {
		t.Fatal(err)
	}
	thirdView := waitSnapshot(t, third.Kernel, func(s kernel.Snapshot) bool {
		return s.Phase == kernel.LoggedIn && len(s.Devices) == 3
	})
	view := waitSnapshot(t, first.Kernel, func(s kernel.Snapshot) bool { return len(s.Devices) == 3 && hasNotice(s, "newDevice") })
	if len(view.Lines) != 0 || thirdView.Account.ID != user.ID {
		t.Fatal("phase-one state included an unexpected account or configured line")
	}
	now := time.Now().Unix()
	if err := first.ReportSession(wire.SessionAuditRequest{Peer: thirdView.Device.UUID, Role: "viewer",
		Mode: "account", Route: "lan", StartedAt: now - 1, EndedAt: now, Result: "ok", Traffic: &wire.SessionTraffic{Sent: 42, Received: 7}}); err != nil {
		t.Fatal(err)
	}
	waitIDCondition(t, "account session traffic", func() bool {
		var n int
		if err := f.db.QueryRow(`SELECT count(*) FROM account_sessions WHERE host_device=? AND viewer_sent=42 AND viewer_received=7 AND bytes=49 AND direct_bytes=49`, thirdView.Device.UUID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n == 1
	})
	if err := first.RenameDevice(t.Context(), secondView.Device.UUID, "Renamed in directory"); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, second.Kernel, func(s kernel.Snapshot) bool { return s.Device.Name == "Renamed in directory" })
	web, err := first.WebLink(t.Context())
	if err != nil || !strings.HasPrefix(web, f.url+"/link/") {
		t.Fatalf("unexpected web link result: %v", err)
	}

	oldSeed := readSeed(t, second.opts)
	if err := first.RemoveDevice(t.Context(), secondView.Device.UUID); err != nil {
		t.Fatal(err)
	}
	removed := waitSnapshot(t, second.Kernel, func(s kernel.Snapshot) bool {
		return s.Phase == kernel.LoggedOut && hasNotice(s, "signedOut")
	})
	if removed.Account != nil || removed.Device.NID != 0 || len(removed.Devices) != 0 ||
		removed.Device.UUID != secondView.Device.UUID || removed.Server.URL != f.url {
		t.Fatal("revocation removed the wrong persisted state")
	}
	if !slices.Contains(first.Snapshot().Revoked, secondView.Device.UUID) {
		t.Fatal("another device did not observe the revoked peer")
	}
	if !bytes.Equal(readSeed(t, second.opts), oldSeed) {
		t.Fatal("revocation changed the device private key")
	}
	second.Close()
	reopened, err := kernel.Open(second.opts)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	if s := reopened.Snapshot(); s.Phase != kernel.LoggedOut || s.Device.UUID != secondView.Device.UUID || s.Server.URL != f.url {
		t.Fatal("revocation did not survive a restart")
	}

	if err := f.service.Accounts.ChangePassword(t.Context(), user.ID, password, replacement, "127.0.0.1"); err != nil {
		t.Fatal(err)
	}
	for _, k := range []*kernel.Kernel{first.Kernel, third.Kernel} {
		waitSnapshot(t, k, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedOut && hasNotice(s, "signedOut") })
	}
	logs := f.logs.String()
	if !strings.Contains(logs, "HTTP request") {
		t.Fatal("no service logs were captured")
	}
	parsed, err := wire.ParseEnrollmentLink(link.Link, true)
	if err != nil {
		t.Fatal(err)
	}
	secrets := []string{password, replacement, parsed.Token, strings.TrimPrefix(web, f.url+"/link/"),
		deviceCode.UserCode, base64.StdEncoding.EncodeToString(oldSeed)}
	for _, instance := range []installation{first, second, third} {
		secrets = append(secrets, base64.StdEncoding.EncodeToString(instance.opts.StorageKey),
			base64.StdEncoding.EncodeToString(readSeed(t, instance.opts)))
	}
	for _, candidate := range secrets {
		if strings.Contains(logs, candidate) {
			t.Fatal("service logs exposed synthetic account secret material")
		}
	}
}

func readSeed(t *testing.T, options kernel.Options) []byte {
	t.Helper()
	return readTestIdentity(t, options).Identity.Seed
}

type testIdentity struct {
	Identity struct {
		Seed []byte `json:"seed"`
	} `json:"identity"`
	Certificate string `json:"certificate"`
}

func readTestIdentity(t *testing.T, options kernel.Options) testIdentity {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(options.StateDir, "kernel.state"))
	if err != nil {
		t.Fatal(err)
	}
	block, err := aes.NewCipher(options.StorageKey)
	if err != nil {
		t.Fatal(err)
	}
	mode, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	plaintext, err := mode.Open(nil, raw[1:13], raw[13:], []byte("QuietDesk kernel state v1"))
	if err != nil {
		t.Fatal(err)
	}
	defer clear(plaintext)
	var state testIdentity
	if err := json.Unmarshal(plaintext, &state); err != nil || len(state.Identity.Seed) != 32 {
		t.Fatal("invalid encrypted device identity")
	}
	return state
}
