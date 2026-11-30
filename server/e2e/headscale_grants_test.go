//go:build headscale

package e2e

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/devices"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/store"
	"quietdesk/server/internal/testclient"
)

type rawNode struct {
	in  *json.Encoder
	out *json.Decoder
	ip  string
}

func startRawNode(t *testing.T, binary, origin, key, hostname string) *rawNode {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	t.Cleanup(cancel)
	process := exec.CommandContext(ctx, binary, "-test.run", "^TestHeadscaleGrantNodeFixture$")
	process.Env = append(os.Environ(), "QUIETDESK_RAW_GRANT_NODE=1")
	input, err := process.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := process.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := process.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = input.Close(); _ = process.Wait() })
	peer := &rawNode{in: json.NewEncoder(input), out: json.NewDecoder(output)}
	if err := peer.in.Encode(struct{ Origin, Key, Host string }{origin, key, hostname}); err != nil {
		t.Fatal("could not start raw overlay fixture")
	}
	var hello struct{ IP, Failure string }
	if err := peer.out.Decode(&hello); err != nil || net.ParseIP(hello.IP) == nil {
		t.Fatalf("raw overlay test node did not become ready: stage %q, decoding %v", hello.Failure, err)
	}
	peer.ip = hello.IP
	return peer
}

func (n *rawNode) dial(t *testing.T, ip string, port int) bool {
	t.Helper()
	if err := n.in.Encode(struct{ Dial string }{net.JoinHostPort(ip, fmt.Sprint(port))}); err != nil {
		t.Fatal("could not send overlay dial test")
	}
	var response struct{ Connected bool }
	if err := n.out.Decode(&response); err != nil {
		t.Fatal("did not receive overlay dial result")
	}
	return response.Connected
}

func signedSessionRequest[T any](t *testing.T, c *testclient.Client, path string, body any) T {
	t.Helper()
	var value T
	response, err := c.Do(t.Context(), http.MethodPost, wire.APIPrefix+path, body)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		var failure wire.ErrorResponse
		_ = json.NewDecoder(io.LimitReader(response.Body, 2048)).Decode(&failure)
		t.Fatalf("%s returned %d (%s)", path, response.StatusCode, failure.Error.Code)
	}
	if err := json.NewDecoder(response.Body).Decode(&value); err != nil {
		t.Fatalf("invalid response on %s", path)
	}
	return value
}

func enrollGrantNode(t *testing.T, f fixture, binary, origin, username string) (*testclient.Client, *rawNode, wire.LoginResponse) {
	t.Helper()
	account, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: username, Password: password})
	if err != nil {
		t.Fatal(err)
	}
	client, err := testclient.New(f.url, f.http.Client(), nil)
	if err != nil {
		t.Fatal(err)
	}
	registration, err := devices.Validate(client.Device)
	if err != nil {
		t.Fatal(err)
	}
	var identity wire.LoginResponse
	if err := store.Transaction(t.Context(), f.db, func(tx *sql.Tx) error {
		var err error
		identity, err = f.service.Devices.Register(t.Context(), tx, account, registration, "127.0.0.1")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	key := signedSessionRequest[wire.LineEnrollResponse](t, client, "/lines/platform/enroll", wire.EmptyRequest{})
	name := fmt.Sprintf("qd-%d", identity.Device.NID)
	node := startRawNode(t, binary, origin, key.AuthKey, name)
	verified := signedSessionRequest[wire.LineNodeResponse](t, client, "/lines/platform/node", wire.LineNodeRequest{IP: node.ip, Hostname: name})
	if !verified.Verified {
		t.Fatal("the real overlay address was not verified through Headscale")
	}
	return client, node, identity
}

func TestRealHeadscaleSessionGrants(t *testing.T) {
	binary := os.Getenv("QUIETDESK_GRANT_NODE_FIXTURE")
	origin, key := os.Getenv("QUIETDESK_HEADSCALE_URL"), os.Getenv("QUIETDESK_HEADSCALE_KEY")
	if binary == "" || origin == "" || key == "" {
		t.Fatal("use run-account-headscale-checks.sh --grants")
	}
	f, fingerprint := pinnedAccountFixture(t)
	if _, err := f.service.Lines.UpsertInstance(t.Context(), lines.InstanceConfig{APIKey: key, Instance: lines.Instance{
		Name: "Real session grant fixture", ControlURL: origin, ManagementURL: origin, Enabled: true, MaxAccounts: 12, MaxNodes: 20,
		GrantsEnabled: true, MaxActiveGrants: 3}}, false); err != nil {
		t.Fatal(err)
	}
	t.Run("exact overlay grant and revocation", func(t *testing.T) {
		viewer, source, _ := enrollGrantNode(t, f, binary, origin, "grant-test-viewer")
		host, target, identity := enrollGrantNode(t, f, binary, origin, "grant-test-host")
		_ = signedSessionRequest[wire.PresenceResponse](t, host, "/presence", wire.PresenceRequest{Sharing: true, Port: 5908,
			AppVersion: "0.8.0", Caps: host.Device.Caps, IDConnect: &wire.IDConnectPresence{Accept: true}})
		if source.dial(t, target.ip, 5908) || target.dial(t, source.ip, 5908) {
			t.Fatal("default policy allowed a new cross-account flow")
		}
		requested := time.Now()
		offer := signedSessionRequest[wire.SessionOffer](t, viewer, "/sessions", wire.CreateSessionRequest{Target: identity.Device.NID})
		if len(offer.Routes) != 1 || offer.Routes[0].Kind != wire.SessionLine || offer.Routes[0].IP != target.ip || offer.Routes[0].Port != 5908 {
			t.Fatal("server did not offer only the verified exact Headscale route")
		}
		for !source.dial(t, target.ip, 5908) {
			if time.Since(requested) >= 15*time.Second {
				t.Fatal("the exact temporary grant did not become reachable within 15 seconds")
			}
		}
		t.Logf("request to first successful overlay echo: %s", time.Since(requested).Truncate(time.Millisecond))
		if source.dial(t, target.ip, 5909) || target.dial(t, source.ip, 5908) {
			t.Fatal("temporary authorization allowed another port or reverse connection")
		}
		ended := time.Now()
		_ = signedSessionRequest[wire.OKResponse](t, viewer, "/sessions/"+offer.Session+"/end", wire.EndSessionRequest{Result: wire.SessionOK})
		for source.dial(t, target.ip, 5908) {
			if time.Since(ended) >= 15*time.Second {
				t.Fatal("the terminated grant saved a routable flow beyond the observation window")
			}
			time.Sleep(40 * time.Millisecond)
		}
		if source.dial(t, target.ip, 5908) {
			t.Fatal("a second fresh flow succeeded after grant deletion")
		}
		t.Logf("end to repeatable overlay denial: %s", time.Since(ended).Truncate(time.Millisecond))
	})
	t.Run("native account ID grant", func(t *testing.T) {
		verifyHeadscaleKernelIDSession(t, f, fingerprint, os.Getenv("QUIETDESK_ACCOUNT_HELPER"))
	})
}
