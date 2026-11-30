//go:build headscale

package e2e

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/headscale"
	"quietdesk/server/internal/lines"
)

func TestRealHeadscalePersonalConnectivity(t *testing.T) {
	helper, binary := os.Getenv("QUIETDESK_ACCOUNT_HELPER"), os.Getenv("QUIETDESK_HEADSCALE_FIXTURE_BIN")
	cliConfig, outage := os.Getenv("QUIETDESK_HEADSCALE_PERSONAL_CONFIG"), os.Getenv("QUIETDESK_HEADSCALE_STOP_PUBLIC")
	publicOrigin, publicKey := os.Getenv("QUIETDESK_HEADSCALE_URL"), os.Getenv("QUIETDESK_HEADSCALE_KEY")
	if helper == "" || binary == "" || cliConfig == "" || outage == "" || publicOrigin == "" || publicKey == "" {
		t.Fatal("use run-account-headscale-checks.sh --personal")
	}
	origin, managementKey := pinnedPersonalHeadscale(t)
	personal := headscale.New(origin, managementKey)
	f := runServer(t)
	ctx := t.Context()
	public, err := f.service.Lines.UpsertInstance(ctx, lines.InstanceConfig{APIKey: publicKey,
		Instance: lines.Instance{Name: "Phase three public Headscale", ControlURL: publicOrigin,
			ManagementURL: publicOrigin, MaxAccounts: 16, MaxNodes: 64, Enabled: true}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := config.Update(ctx, f.db, func(settings *config.Settings) error {
		settings.PersonalLines = true
		settings.PersonalLineAllowlist = []string{"127.0.0.1/32"}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	for _, mode := range []string{"managed", "shared_key", "interactive"} {
		t.Run(mode, func(t *testing.T) {
			start := time.Now()
			name := "phase3-" + strings.ReplaceAll(mode, "_", "-")
			account, err := f.service.Accounts.CreateAccount(t.Context(), accounts.NewAccount{
				Username: name, Password: password,
			}, "user", "127.0.0.1")
			if err != nil {
				t.Fatal(err)
			}
			user, err := personal.CreateUser(t.Context(), name)
			if err != nil {
				t.Fatal(err)
			}
			input := lines.PersonalInput{Kind: lines.PersonalHeadscale, Name: "Phase three " + mode, ControlURL: origin, Enrollment: mode}
			switch mode {
			case "managed":
				input.APIKey, input.User, input.ManagedConsent = managementKey, user.Name, true
			case "shared_key":
				key, expires := realReusableKey(t, binary, cliConfig, user.ID)
				input.SharedKey, input.CredentialExpiresAt = key, &expires
			}
			if err := f.service.Lines.PutPersonal(t.Context(), auth.Actor{AccountID: account.ID}, input); err != nil {
				t.Fatal(err)
			}
			list, err := f.service.Lines.ListPersonal(t.Context(), account.ID)
			if err != nil || len(list.Lines) != 1 || list.Lines[0].Enrollment != mode {
				t.Fatal("configured personal line was not published")
			}
			personalID := list.Lines[0].ID
			host := startNative(t, helper, f.url, name+" host")
			viewer := startNative(t, helper, f.url, name+" viewer")
			listener, _, port := openEchoListeners(t)
			host.require(t, "account.host.set", kernel.HostStatus{Sharing: true, Port: port, LAN: []string{}}, nil)
			host.login(t, name)
			viewer.login(t, name)
			if mode == "interactive" {
				approveBrowserNodes(t, binary, cliConfig, user.Name, origin, personalID, host, viewer)
			}
			hostState := awaitNative(t, host, func(s kernel.Snapshot) bool {
				return platformOnline(s, 1) && lineHasState(s, personalID, "running") && personalAuthURL(s, personalID) == ""
			})
			viewerState := awaitNative(t, viewer, func(s kernel.Snapshot) bool {
				return platformOnline(s, 1) && lineHasState(s, personalID, "running") && personalAuthURL(s, personalID) == ""
			})
			if hostState.Account.ID != account.ID || viewerState.Account.ID != account.ID {
				t.Fatal("both registered devices must belong to the configured account")
			}
			assertPersonalMembership(t, personal, user, personalID, hostState, viewerState)
			exchanges := servePersonalAuthenticatedEcho(listener, host)
			plan := awaitLinePlan(t, viewer, hostState.Device.UUID, personalID, lines.Platform)
			assertPersonalEcho(t, viewer, hostState.Device.UUID, plan.Routes[0], exchanges)
			t.Logf("PASS %s: two devices enrolled in the personal Headscale; personal first; QDAX and authenticated TCP echo (%s)",
				mode, time.Since(start).Truncate(time.Millisecond))

			if mode != "interactive" {
				return
			}
			viewer.require(t, "account.line.setEnabled", map[string]any{"line": personalID, "enabled": false}, nil)
			awaitNative(t, viewer, func(s kernel.Snapshot) bool { return lineHasState(s, personalID, "disabled") })
			plan = awaitLinePlan(t, viewer, hostState.Device.UUID, lines.Platform)
			assertPersonalEcho(t, viewer, hostState.Device.UUID, plan.Routes[0], exchanges)
			t.Log("PASS local personal-line disable selected the public line and authenticated echo")

			viewer.require(t, "account.line.setEnabled", map[string]any{"line": personalID, "enabled": true}, nil)
			awaitLinePlan(t, viewer, hostState.Device.UUID, personalID, lines.Platform)
			stopPublicHeadscale(t, outage, f, public.ID)
			for _, peer := range []*nativeProcess{host, viewer} {
				awaitNative(t, peer, func(s kernel.Snapshot) bool {
					return lineHasState(s, lines.Platform, "unavailable") && lineHasState(s, personalID, "running")
				})
			}
			plan = awaitLinePlan(t, viewer, hostState.Device.UUID, personalID)
			assertPersonalEcho(t, viewer, hostState.Device.UUID, plan.Routes[0], exchanges)
			t.Log("PASS public Headscale stopped; production health checks removed the public route and personal authenticated echo succeeded")
		})
	}
}

func runHeadscaleCLI(ctx context.Context, binary, cfg string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, binary, append([]string{"--config", cfg, "--output", "json"}, args...)...)
	command.Dir = filepath.Dir(cfg)
	return command.Output()
}

func realReusableKey(t *testing.T, binary, cfg, userID string) (string, int64) {
	t.Helper()
	raw, err := runHeadscaleCLI(t.Context(), binary, cfg, "preauthkeys", "create",
		"--user", userID, "--reusable", "--expiration", "10m")
	defer clear(raw)
	var key struct {
		Key        string `json:"key"`
		Reusable   bool   `json:"reusable"`
		Expiration struct {
			Seconds int64 `json:"seconds"`
		} `json:"expiration"`
	}
	if err != nil || json.Unmarshal(raw, &key) != nil || key.Key == "" || !key.Reusable ||
		key.Expiration.Seconds <= time.Now().Unix() {
		t.Fatal("Headscale CLI did not issue a reusable key with an expiry")
	}
	return key.Key, key.Expiration.Seconds
}

func lineHasState(snapshot kernel.Snapshot, id, state string) bool {
	return slices.ContainsFunc(snapshot.Lines, func(line kernel.LineSnapshot) bool { return line.ID == id && line.State == state })
}

func personalAuthURL(snapshot kernel.Snapshot, id string) string {
	for _, line := range snapshot.Lines {
		if line.ID == id {
			return line.AuthURL
		}
	}
	return ""
}

func approveBrowserNodes(t *testing.T, binary, cfg, user, origin, line string, peers ...*nativeProcess) {
	t.Helper()
	for _, peer := range peers {
		state := awaitNative(t, peer, func(s kernel.Snapshot) bool {
			return s.Phase == kernel.LoggedIn && lineHasState(s, line, "needsLogin")
		})
		if personalAuthURL(state, line) != "" {
			t.Fatal("interactive URL arrived before the explicit login")
		}
		peer.require(t, "account.line.login", map[string]string{"line": line}, nil)
	}
	for _, peer := range peers {
		state := awaitNative(t, peer, func(s kernel.Snapshot) bool { return personalAuthURL(s, line) != "" })
		value, err := wire.ValidTailnetAuthURL(personalAuthURL(state, line), origin)
		if err != nil {
			t.Fatal("interactive login URL came from another control origin")
		}
		parsed, err := url.Parse(value)
		if err != nil {
			t.Fatal("could not parse the validated Headscale login URL")
		}
		authID, ok := strings.CutPrefix(parsed.Path, "/register/")
		if !ok || authID == "" || strings.ContainsRune(authID, '/') {
			t.Fatal("Headscale browser URL did not carry one registration ID")
		}
		if _, err := runHeadscaleCLI(t.Context(), binary, cfg, "auth", "register", "--auth-id", authID, "--user", user); err != nil {
			t.Fatal("Headscale CLI could not approve the requested browser registration")
		}
	}
}

func assertPersonalMembership(t *testing.T, personal headscale.Client, user headscale.User, lineID string, peers ...kernel.Snapshot) {
	t.Helper()
	nodes, err := personal.Nodes(t.Context(), user.Name)
	if err != nil {
		t.Fatal("could not query personal Headscale registrations")
	}
	for _, peer := range peers {
		var ip string
		for _, line := range peer.Lines {
			if line.ID == lineID {
				ip = line.IP
			}
		}
		if ip == "" || !slices.ContainsFunc(nodes, func(node headscale.Node) bool {
			return node.User != nil && node.User.ID == user.ID && slices.Contains(node.IPAddresses, ip)
		}) {
			t.Fatal("personal Headscale did not register the authentic account device under the owned user")
		}
	}
}

func awaitLinePlan(t *testing.T, viewer *nativeProcess, host string, lines ...string) kernel.RoutePlan {
	t.Helper()
	var plan kernel.RoutePlan
	awaitNative(t, viewer, func(s kernel.Snapshot) bool {
		if !peerPresent(s.Devices, host, "", "connectable") ||
			viewer.call("account.routes", map[string]string{"uuid": host}, &plan) != nil ||
			plan.Target.UUID != host || len(plan.Routes) != len(lines) {
			return false
		}
		for i, line := range lines {
			if plan.Routes[i].Kind != "line" || plan.Routes[i].Line != line {
				return false
			}
		}
		return true
	})
	return plan
}

func stopPublicHeadscale(t *testing.T, marker string, f fixture, instance string) {
	t.Helper()
	request, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		t.Fatal("could not request the fixture-only public outage")
	}
	if err := request.Close(); err != nil {
		t.Fatal("could not close fixture outage request")
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		if _, err := os.Stat(marker + ".done"); err == nil {
			break
		}
		if !time.Now().Before(deadline) {
			t.Fatal("public Headscale fixture did not stop")
		}
		time.Sleep(50 * time.Millisecond)
	}
	for range 3 {
		if _, err := f.service.Lines.CheckInstance(t.Context(), instance); err == nil {
			t.Fatal("public Headscale still passed a production health check during the outage")
		}
	}
}

func servePersonalAuthenticatedEcho(listener net.Listener, host *nativeProcess) <-chan error {
	results := make(chan error, 4)
	go func() {
		defer close(results)
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			results <- func() error {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(12 * time.Second))
				prefix := make([]byte, len(wire.ExchangePrefix))
				if _, err := io.ReadFull(conn, prefix); err != nil || string(prefix) != wire.ExchangePrefix {
					return errors.New("personal route did not deliver a QDAX connection")
				}
				return exchangeHostThen(conn, host, wire.ScopeFull, "", func(key []byte) error {
					challenge := make([]byte, 32)
					if _, err := io.ReadFull(conn, challenge); err != nil {
						return err
					}
					mac := hmac.New(sha256.New, key)
					mac.Write(challenge)
					_, err := conn.Write(mac.Sum(challenge))
					return err
				})
			}()
		}
	}()
	return results
}

func assertPersonalEcho(t *testing.T, viewer *nativeProcess, host string, route kernel.Route, results <-chan error) {
	t.Helper()
	var opened struct {
		Port uint16 `json:"localPort"`
	}
	viewer.require(t, "account.line.open", map[string]any{"line": route.Line, "ip": route.IP, "port": route.Port}, &opened)
	defer viewer.require(t, "account.line.close", map[string]uint16{"localPort": opened.Port}, nil)
	conn, err := net.DialTimeout("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(int(opened.Port))), 5*time.Second)
	if err != nil {
		t.Fatal("could not dial the selected real Headscale forward", err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(12 * time.Second))
	result := exchangeViewerOnConnection(t, viewer, conn, map[string]string{"mode": "account", "uuid": host})
	key := result.Credential.Key
	defer clear(key)
	if result.Credential.Scope != wire.ScopeFull || len(key) != 32 {
		t.Fatal("personal QDAX did not produce a full-scope authenticated credential")
	}

	challenge := make([]byte, 32)
	if _, err := rand.Read(challenge); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write(challenge); err != nil {
		t.Fatal(err)
	}
	var reply [32 + sha256.Size]byte
	mac := hmac.New(sha256.New, key)
	mac.Write(challenge)
	if _, err := io.ReadFull(conn, reply[:]); err != nil || !bytes.Equal(reply[:32], challenge) ||
		!hmac.Equal(reply[32:], mac.Sum(nil)) {
		t.Fatal("authenticated echo did not return over the selected Headscale circuit")
	}
	select {
	case err, ok := <-results:
		if err != nil || !ok {
			t.Fatalf("authenticated Headscale host echo failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("authenticated Headscale host echo did not finish")
	}
}
