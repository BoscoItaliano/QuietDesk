package e2e

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"testing"
	"time"

	"quietdesk/account/wire"
	protocol "quietdesk/relay"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/lines"
)

type nativeRelaySyncManifest struct {
	Type        string `json:"type"`
	Origin      string `json:"origin"`
	Fingerprint string `json:"fingerprint"`
	Username    string `json:"username"`
	Endpoint    string `json:"endpoint"`
	CertSHA256  string `json:"certSHA256"`
	Alternative string `json:"alternative"`
}

func TestNativeRelaySyncFixture(t *testing.T) {
	if os.Getenv("QUIETDESK_RELAY_SYNC_FIXTURE") != "1" {
		t.Skip("started explicitly by native relay config checks")
	}
	ctx, stop := signal.NotifyContext(t.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	input := bufio.NewReaderSize(os.Stdin, 4096)
	line, err := readRelayFixtureLine(ctx, input)
	if ctx.Err() != nil {
		return
	}
	var credentials struct {
		Password string `json:"password"`
	}
	if err != nil || json.Unmarshal(line, &credentials) != nil || credentials.Password == "" {
		t.Fatal("fixture requires a synthetic password in the first stdin JSON line")
	}
	clear(line)

	f, fingerprint := pinnedAccountFixture(t)
	defer f.http.CloseClientConnections()
	const username = "fixture-relay-sync"
	account, err := f.service.Accounts.CreateAccount(ctx, accounts.NewAccount{Username: username, Password: credentials.Password}, "user", "127.0.0.1")
	credentials.Password = ""
	if err != nil {
		t.Fatal("could not provision the relay sync fixture account")
	}
	actor := auth.Actor{AccountID: account.ID, IP: "127.0.0.1"}
	var key [32]byte
	if _, err := rand.Read(key[:]); err != nil {
		t.Fatal("could not generate the relay fixture access key")
	}
	defer clear(key[:])
	address, pin, trust, stopPrimary, startPrimary, capacityPrimary := startRestartableRelayFixture(t, protocol.Config{AccessKey: key[:]})
	alternative, altPin, _ := startRelayFixture(t, protocol.Config{AccessKey: key[:]})
	checkFixtureAccessKey(t, address, trust, key[:])

	if err := f.service.Lines.PutRelayConfig(ctx, actor, lines.RelayConfigInput{
		RelayConfigMetadata: lines.RelayConfigMetadata{Name: "Fixture alternative", Address: "tls://" + alternative, CertSHA256: altPin},
		AccessKey:           hex.EncodeToString(key[:]),
	}); err != nil {
		t.Fatal("could not provision the synthetic relay alternative")
	}
	var nodeID string
	restore := func() {
		t.Helper()
		if nodeID != "" {
			return
		}
		err := f.service.Lines.PutRelayConfig(ctx, actor, lines.RelayConfigInput{
			RelayConfigMetadata: lines.RelayConfigMetadata{Name: "合成账号中继", Address: "tls://" + address, CertSHA256: pin},
			AccessKey:           hex.EncodeToString(key[:]),
		})
		if err != nil {
			t.Fatal("could not provision the synthetic account relay config")
		}
		list, err := f.service.Lines.ListRelayConfigMetadata(ctx, account.ID)
		if err != nil || len(list.Nodes) != 2 {
			t.Fatal("synthetic relay config was not available")
		}
		for _, node := range list.Nodes {
			if node.Address == "tls://"+address {
				nodeID = node.ID
			}
		}
		if nodeID == "" {
			t.Fatal("primary relay missing from fixture account")
		}
	}
	restore()
	reply, err := f.http.Client().Get(f.url + wire.APIPrefix + "/server/info")
	if err != nil {
		t.Fatal("fixture HTTPS account service did not become ready")
	}
	var info wire.ServerInfo
	err = json.NewDecoder(reply.Body).Decode(&info)
	_ = reply.Body.Close()
	if err != nil || reply.StatusCode != http.StatusOK || info.ServerID != f.issuer || !info.Features.RelayConfigs {
		t.Fatal("fixture account service did not advertise relay config synchronization")
	}
	output := json.NewEncoder(os.Stdout)
	if err := output.Encode(nativeRelaySyncManifest{
		Type: "ready", Origin: f.url, Fingerprint: fingerprint, Username: username,
		Endpoint: "tls://" + address, CertSHA256: pin, Alternative: "tls://" + alternative,
	}); err != nil {
		t.Fatal("could not publish fixture readiness")
	}
	for {
		line, err := readRelayFixtureLine(ctx, input)
		if ctx.Err() != nil || errors.Is(err, io.EOF) {
			return
		}
		var control struct {
			Op string `json:"op"`
		}
		if err != nil || json.Unmarshal(line, &control) != nil {
			t.Fatal("fixture control must be valid JSON")
		}
		switch control.Op {
		case "capacity":
			capacityPrimary()
		case "outage":
			stopPrimary()
		case "recovery":
			stopPrimary()
			startPrimary()
		case "delete":
			if nodeID != "" {
				if err := f.service.Lines.DeleteRelayConfig(ctx, actor, nodeID); err != nil {
					t.Fatal("could not remove the synthetic account relay config")
				}
				nodeID = ""
			}
		case "restore":
			restore()
		default:
			t.Fatal("unknown relay sync fixture control")
		}
		if err := output.Encode(map[string]string{"type": "ack", "op": control.Op}); err != nil {
			t.Fatal("could not acknowledge the relay sync fixture control")
		}
	}
}

func readRelayFixtureLine(ctx context.Context, input *bufio.Reader) ([]byte, error) {
	type result struct {
		data []byte
		err  error
	}
	line := make(chan result, 1)
	// A parent can keep the stdin pipe open while sending SIGTERM.
	go func() {
		data, err := input.ReadSlice('\n')
		line <- result{data, err}
	}()
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case item := <-line:
		return item.data, item.err
	}
}

func checkFixtureAccessKey(t *testing.T, address string, trust *tls.Config, key []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	dialer := tls.Dialer{NetDialer: &net.Dialer{}, Config: trust}
	conn, err := dialer.DialContext(ctx, "tcp4", address)
	if err != nil {
		t.Fatal("fixture relay TLS did not become ready")
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	if err := protocol.WriteMessage(conn, protocol.Message{Op: "info", AccessKey: key}); err != nil {
		t.Fatal("could not send the fixture relay access-key check")
	}
	reply, err := protocol.ReadMessage(conn)
	if err != nil || reply.Op != "nodeInfo" {
		t.Fatal("fixture did not authorize the synthetic relay access key")
	}
}
