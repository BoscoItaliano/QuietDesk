package e2e

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/signal"
	"syscall"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
)

type nativeIDAccounts struct {
	Host    string `json:"host"`
	Viewer  string `json:"viewer"`
	Lockout string `json:"lockout"`
}

type nativeIDFixtureManifest struct {
	Type        string           `json:"type"`
	Origin      string           `json:"origin"`
	Fingerprint string           `json:"fingerprint"`
	ServerID    string           `json:"serverID"`
	Accounts    nativeIDAccounts `json:"accounts"`
	Relay       struct {
		Node       string  `json:"node"`
		Endpoint   string  `json:"endpoint"`
		CertSHA256 *string `json:"certSHA256"`
	} `json:"relay"`
}

func TestNativeIDConnectFixture(t *testing.T) {
	if os.Getenv("QUIETDESK_IDCONNECT_FIXTURE") != "1" {
		t.Skip("started explicitly by native ID connection checks")
	}
	ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-ctx.Done():
			_ = os.Stdin.Close()
		case <-done:
		}
	}()
	input := bufio.NewReaderSize(os.Stdin, 4096)
	line, err := input.ReadSlice('\n')
	if ctx.Err() != nil {
		return
	}
	var credentials struct {
		Host    string `json:"hostPassword"`
		Viewer  string `json:"viewerPassword"`
		Lockout string `json:"lockoutPassword"`
	}
	if err != nil || json.Unmarshal(line, &credentials) != nil || credentials.Host == credentials.Viewer ||
		credentials.Host == credentials.Lockout || credentials.Viewer == credentials.Lockout {
		t.Fatal("fixture requires distinct synthetic passwords in the first stdin JSON line")
	}
	clear(line)

	source := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	certificate := source.TLS.Certificates[0]
	source.Close()
	f := runAccountFixture(t, &certificate)
	defer f.http.CloseClientConnections()
	manifest := nativeIDFixtureManifest{Type: "ready", Origin: f.url, ServerID: f.issuer,
		Accounts: nativeIDAccounts{Host: "fixture-id-host", Viewer: "fixture-id-viewer", Lockout: "fixture-id-lockout"}}
	fingerprint := sha256.Sum256(f.http.Certificate().Raw)
	manifest.Fingerprint = hex.EncodeToString(fingerprint[:])
	for _, account := range []struct{ username, password string }{
		{manifest.Accounts.Host, credentials.Host}, {manifest.Accounts.Viewer, credentials.Viewer}, {manifest.Accounts.Lockout, credentials.Lockout},
	} {
		if _, err := f.service.Accounts.CreateAccount(ctx, accounts.NewAccount{Username: account.username, Password: account.password}, "user", "127.0.0.1"); err != nil {
			t.Fatal("could not provision a synthetic fixture account")
		}
	}
	accountIDRelay(t, f)
	nodes, err := f.service.Relay.List(ctx)
	if err != nil || len(nodes) != 1 || !nodes[0].Health.Ticket || !nodes[0].Health.UDP || nodes[0].CertSHA256 == nil {
		t.Fatal("fixture relay did not report ticket and UDP capability")
	}
	manifest.Relay.Node, manifest.Relay.Endpoint, manifest.Relay.CertSHA256 = nodes[0].ID, nodes[0].Address, nodes[0].CertSHA256
	reply, err := f.http.Client().Get(f.url + wire.APIPrefix + "/server/info")
	if err != nil {
		t.Fatal("fixture HTTPS account service did not become ready")
	}
	var info wire.ServerInfo
	err = json.NewDecoder(reply.Body).Decode(&info)
	_ = reply.Body.Close()
	if err != nil || reply.StatusCode != http.StatusOK || info.ServerID != f.issuer || !info.Features.PlatformRelay || !info.Features.IDConnect {
		t.Fatal("fixture account service did not advertise verified ID connection")
	}
	if err := json.NewEncoder(os.Stdout).Encode(manifest); err != nil {
		t.Fatal("could not publish fixture readiness")
	}
	owner := make(chan error, 1)
	go func() { _, err := io.Copy(io.Discard, input); owner <- err }()
	select {
	case <-ctx.Done():
	case err := <-owner:
		if err != nil && ctx.Err() == nil {
			t.Fatal("could not wait for the fixture owner")
		}
	}
}
