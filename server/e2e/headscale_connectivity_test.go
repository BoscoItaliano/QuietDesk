//go:build headscale

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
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
	"sync"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/kernel/bridge"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/headscale"
	"quietdesk/server/internal/lines"
)

type nativeReply struct {
	ID     uint64          `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *kernel.Error   `json:"error"`
}

type nativeProcess struct {
	mu        sync.Mutex
	number    uint64
	command   *exec.Cmd
	input     io.WriteCloser
	output    chan nativeReply
	done      chan error
	cancel    context.CancelFunc
	closeOnce sync.Once
	closeErr  error
	program   string
	directory string
	config    bridge.StartParams
}

func startNative(t *testing.T, executable, serverOrigin, name string) *nativeProcess {
	t.Helper()
	var storage [32]byte
	if _, err := rand.Read(storage[:]); err != nil {
		t.Fatal(err)
	}
	foreground := true
	params := bridge.StartParams{StorageKey: base64.StdEncoding.EncodeToString(storage[:]), DefaultServer: serverOrigin,
		Foreground: &foreground, Device: kernel.DeviceMetadata{Name: name, Platform: "macos", AppVersion: "0.8.0",
			OSVersion: "14", Caps: []string{"host", "viewer", "qdax1", "scope-full1"}}}
	clear(storage[:])
	return startNativeAt(t, executable, filepath.Join(t.TempDir(), "account"), params)
}

func startNativeAt(t *testing.T, executable, directory string, params bridge.StartParams) *nativeProcess {
	t.Helper()
	ctx, stop := context.WithTimeout(context.Background(), 3*time.Minute)
	t.Cleanup(stop)
	command := exec.CommandContext(ctx, executable, "--account", "--state-dir", directory, "--test-loopback")
	command.Stderr = io.Discard
	input, err := command.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := command.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	p := &nativeProcess{command: command, input: input, output: make(chan nativeReply, 16), done: make(chan error, 1),
		cancel: stop, program: executable, directory: directory, config: params}
	go func() {
		defer close(p.output)
		decoder := json.NewDecoder(bufio.NewReader(raw))
		for {
			var reply nativeReply
			if err := decoder.Decode(&reply); err != nil {
				return
			}
			select {
			case p.output <- reply:
			case <-ctx.Done():
				return
			}
		}
	}()
	go func() { p.done <- command.Wait() }()
	t.Cleanup(func() {
		if err := p.close(); err != nil {
			t.Errorf("account helper shutdown: %v", err)
		}
	})
	p.require(t, "account.start", params, nil)
	return p
}

func (p *nativeProcess) close() error {
	p.closeOnce.Do(func() {
		_ = p.input.Close()
		select {
		case p.closeErr = <-p.done:
		case <-time.After(3 * time.Second):
			p.cancel()
			<-p.done
			p.closeErr = errors.New("account helper did not stop within three seconds of EOF")
		}
	})
	return p.closeErr
}

func (p *nativeProcess) call(op string, input, output any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if input == nil {
		input = struct{}{}
	}
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	p.number++
	if err := json.NewEncoder(p.input).Encode(bridge.Request{ID: p.number, Op: op, Params: raw}); err != nil {
		return err
	}
	defer clear(raw)
	select {
	case response, ok := <-p.output:
		if !ok || response.ID != p.number {
			return errors.New("account helper returned an invalid reply")
		}
		if response.Error != nil {
			return *response.Error
		}
		if output != nil {
			defer clear(response.Result)
			return json.Unmarshal(response.Result, output)
		}
		return nil
	case <-time.After(20 * time.Second):
		return errors.New("account helper did not return a result")
	}
}

func (p *nativeProcess) require(t *testing.T, op string, input, output any) {
	t.Helper()
	if err := p.call(op, input, output); err != nil {
		t.Fatalf("%s: %v", op, err)
	}
}

func (p *nativeProcess) login(t *testing.T, username string) {
	t.Helper()
	p.require(t, "account.login.password", map[string]string{"username": username, "password": password}, nil)
}

func awaitNative(t *testing.T, p *nativeProcess, predicate func(kernel.Snapshot) bool) kernel.Snapshot {
	t.Helper()
	var s kernel.Snapshot
	for deadline := time.Now().Add(85 * time.Second); time.Now().Before(deadline); {
		p.require(t, "account.state", nil, &s)
		if s.Login.Error != nil {
			t.Fatalf("account login failed: %s", s.Login.Error.Code)
		}
		if predicate(s) {
			return s
		}
		time.Sleep(100 * time.Millisecond)
	}
	for i := range s.Lines {
		s.Lines[i].AuthURL = ""
	}
	t.Fatalf("native account state did not synchronize: phase=%s lines=%v devices=%d", s.Phase, s.Lines, len(s.Devices))
	return kernel.Snapshot{}
}

func platformOnline(view kernel.Snapshot, peerCount int) bool {
	return view.Phase == kernel.LoggedIn && slices.ContainsFunc(view.Lines, func(line kernel.LineSnapshot) bool {
		return line.ID == "platform" && line.State == "running" && line.IP != "" && line.Peers == peerCount
	})
}

func TestRealHeadscaleAccountConnectivity(t *testing.T) {
	helper := os.Getenv("QUIETDESK_ACCOUNT_HELPER")
	upstream, managementKey := os.Getenv("QUIETDESK_HEADSCALE_URL"), os.Getenv("QUIETDESK_HEADSCALE_KEY")
	if helper == "" || upstream == "" || managementKey == "" {
		t.Fatal("use run-account-headscale-checks.sh --connectivity")
	}
	f := runServer(t)
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		for record := range strings.SplitSeq(f.logs.String(), "\n") {
			var entry struct {
				Route  string `json:"route"`
				Status int    `json:"status"`
			}
			if json.Unmarshal([]byte(record), &entry) == nil && strings.Contains(entry.Route, "/lines") {
				t.Logf("fixture line request: %s %d", entry.Route, entry.Status)
			}
		}
	})
	instance, err := f.service.Lines.UpsertInstance(t.Context(), lines.InstanceConfig{APIKey: managementKey,
		Instance: lines.Instance{Name: "Real Headscale connectivity fixture", ControlURL: upstream, ManagementURL: upstream,
			MaxAccounts: 16, MaxNodes: 64, Enabled: true}}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, username := range []string{"connectivity-alice", "connectivity-bob"} {
		if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
	}
	const rssUsername = "connectivity-rss"
	rssAccount, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: rssUsername, Password: password})
	if err != nil {
		t.Fatal(err)
	}
	personalID := secondLineFixture(t, f, rssAccount.ID)
	host := startNative(t, helper, f.url, "Connectivity host")
	none := measureRSS(t, host)
	tcp, udp, port := openEchoListeners(t)
	host.require(t, "account.host.set", kernel.HostStatus{Sharing: true, Port: port, UDP: true, LAN: []string{}}, nil)
	firstLoginStarted := time.Now()
	host.login(t, "connectivity-alice")
	viewer := startNative(t, helper, f.url, "Connectivity viewer")
	viewer.login(t, "connectivity-alice")
	outsider := startNative(t, helper, f.url, "Connectivity outsider")
	outsider.login(t, "connectivity-bob")

	hostState := awaitNative(t, host, func(s kernel.Snapshot) bool { return platformOnline(s, 1) })
	viewerState := awaitNative(t, viewer, func(s kernel.Snapshot) bool {
		return platformOnline(s, 1) && peerPresent(s.Devices, hostState.Device.UUID, "", "connectable")
	})
	outsiderState := awaitNative(t, outsider, func(s kernel.Snapshot) bool { return platformOnline(s, 0) })
	firstEnrollment := time.Since(firstLoginStarted)
	if firstEnrollment >= 55*time.Second {
		t.Fatalf("initial enrollment waited through the old cancellation cooldown: %s", firstEnrollment.Truncate(time.Millisecond))
	}
	t.Logf("Initial enrollment and isolated peer maps ready in %s", firstEnrollment.Truncate(time.Millisecond))
	one := measureRSS(t, host)
	if peerPresent(hostState.Devices, outsiderState.Device.UUID, "", "") ||
		peerPresent(outsiderState.Devices, hostState.Device.UUID, "", "") {
		t.Fatal("account directory revealed another account")
	}
	var plan kernel.RoutePlan
	routeInput := map[string]string{"uuid": hostState.Device.UUID}
	awaitNative(t, viewer, func(kernel.Snapshot) bool {
		if err := viewer.call("account.routes", routeInput, &plan); err != nil {
			return false
		}
		return slices.ContainsFunc(plan.Routes, func(route kernel.Route) bool { return route.Kind == "line" })
	})
	line := plan.Routes[slices.IndexFunc(plan.Routes, func(route kernel.Route) bool { return route.Kind == "line" })]
	bridgeParams := map[string]any{"line": line.Line, "ip": line.IP, "port": line.Port}
	opened := struct {
		LocalPort uint16 `json:"localPort"`
	}{}
	viewer.require(t, "account.line.open", bridgeParams, &opened)
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(int(opened.LocalPort)))
	qdaxErrors := make(chan error, 1)
	go receiveConnectivityTCP(tcp, host, qdaxErrors)
	go echoPacket(udp)
	const derpBytes = 16 << 10
	assertEchoData(t, "tcp", address, bytes.Repeat([]byte("D"), derpBytes))
	const directBytes = 256 << 10
	assertEchoData(t, "tcp4", tcp.Addr().String(), bytes.Repeat([]byte("L"), directBytes))
	assertEcho(t, "udp", address)
	assertQDAX(t, viewer, hostState.Device.UUID, address)
	select {
	case err := <-qdaxErrors:
		if err != nil {
			t.Fatalf("host exchange over Headscale failed: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("host exchange did not finish")
	}
	if err := outsider.call("account.line.open", bridgeParams, nil); err == nil {
		t.Fatal("another account opened the host's actual peer address")
	}
	outsiderIP := outsiderState.Lines[0].IP
	if err := viewer.call("account.line.open", map[string]any{"line": "platform", "ip": outsiderIP, "port": port}, nil); err == nil {
		t.Fatal("same-account viewer could open an unrelated peer's address")
	}
	if plan.Target.UUID != hostState.Device.UUID || viewerState.Account.ID != hostState.Account.ID {
		t.Fatal("transport did not select the verified host")
	}
	viewer.require(t, "account.line.close", map[string]uint16{"localPort": opened.LocalPort}, nil)
	awaitPublicTraffic(t, f, hostState.Account.ID, instance.ID, hostState.Device.UUID, viewerState.Device.UUID, derpBytes, directBytes)
	beforeRestart := strings.Count(f.logs.String(), "/lines/{line}/enroll")
	if beforeRestart < 3 {
		t.Fatal("fixture did not observe initial enrollment requests")
	}
	if err := host.close(); err != nil {
		t.Fatal(err)
	}
	restarted := startNativeAt(t, host.program, host.directory, host.config)
	restartedView := awaitNative(t, restarted, func(s kernel.Snapshot) bool { return platformOnline(s, 1) })
	if restartedView.Device.UUID != hostState.Device.UUID || restartedView.Lines[0].IP != hostState.Lines[0].IP ||
		strings.Count(f.logs.String(), "/lines/{line}/enroll") != beforeRestart {
		t.Fatal("restarting requested another enrollment or replaced the registered node")
	}
	t.Log("Real Headscale TCP, UDP, QDAX, cross-account isolation and registered restart verified")

	multi := startNative(t, helper, f.url, "Two-line RSS fixture")
	multi.login(t, rssUsername)
	awaitNative(t, multi, func(s kernel.Snapshot) bool {
		return platformOnline(s, 0) && len(s.Lines) == 2 && slices.ContainsFunc(s.Lines, func(status kernel.LineSnapshot) bool {
			return status.ID == personalID && status.State == "running" && status.IP != ""
		})
	})
	two := measureRSS(t, multi)
	t.Logf("Account helper RSS (KiB), median of 3 samples: 0=%d, 1=%d, 2=%d (public and managed personal lines)", none, one, two)
}

func awaitPublicTraffic(t *testing.T, f fixture, account, node, host, viewer string, payloadSize, directSize int64) {
	t.Helper()
	const query = `SELECT coalesce(sum(CASE WHEN device=? THEN bytes ELSE 0 END),0),
		coalesce(sum(CASE WHEN device=? THEN bytes ELSE 0 END),0),
		(SELECT coalesce(sum(bytes),0) FROM public_derp_usage_daily WHERE account=? AND node=?)
		FROM public_derp_usage_series WHERE account=? AND node=?`
	var hostBytes, viewerBytes, total int64
	for end := time.Now().Add(45 * time.Second); time.Now().Before(end); {
		if err := f.db.QueryRowContext(t.Context(), query, host, viewer, account, node, account, node).
			Scan(&hostBytes, &viewerBytes, &total); err != nil {
			t.Fatal(err)
		}
		if hostBytes >= payloadSize && viewerBytes >= payloadSize {
			if total != hostBytes+viewerBytes || total >= directSize {
				t.Fatalf("public DERP accounting: host=%d viewer=%d total=%d", hostBytes, viewerBytes, total)
			}
			t.Logf("DERP echo %d bytes per direction, direct socket echo %d per direction; public account/node recorded host=%d viewer=%d total=%d",
				payloadSize, directSize, hostBytes, viewerBytes, total)
			return
		}
		time.Sleep(250 * time.Millisecond)
	}
	t.Fatalf("missing automatic public DERP report: host=%d viewer=%d total=%d", hostBytes, viewerBytes, total)
}

func measureRSS(t *testing.T, process *nativeProcess) int {
	t.Helper()
	samples := make([]int, 0, 3)
	for range 3 {
		pid := strconv.Itoa(process.command.Process.Pid)
		value, err := exec.Command("ps", "-o", "rss=", "-p", pid).Output()
		if err != nil {
			t.Fatal("could not read account helper RSS", err)
		}
		kib, err := strconv.Atoi(strings.TrimSpace(string(value)))
		if err != nil || kib <= 0 {
			t.Fatal("ps did not report an account helper RSS")
		}
		samples = append(samples, kib)
		time.Sleep(100 * time.Millisecond)
	}
	slices.Sort(samples)
	return samples[1]
}

func openEchoListeners(t *testing.T) (net.Listener, net.PacketConn, int) {
	t.Helper()
	for range 8 {
		tcp, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		udp, err := net.ListenPacket("udp4", tcp.Addr().String())
		if err == nil {
			t.Cleanup(func() { tcp.Close(); udp.Close() })
			return tcp, udp, tcp.Addr().(*net.TCPAddr).Port
		}
		tcp.Close()
	}
	t.Fatal("could not allocate a TCP/UDP echo port")
	return nil, nil, 0
}

func echoPacket(udp net.PacketConn) {
	packet := make([]byte, 2048)
	for {
		count, peer, err := udp.ReadFrom(packet)
		if err != nil {
			return
		}
		_, _ = udp.WriteTo(packet[:count], peer)
	}
}

func receiveConnectivityTCP(listener net.Listener, host *nativeProcess, exchanges chan<- error) {
	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		func() {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(12 * time.Second))
			var head [5]byte
			if _, err := io.ReadFull(conn, head[:]); err != nil {
				return
			}
			if string(head[:]) == wire.ExchangePrefix {
				exchanges <- exchangeHost(conn, host, wire.ScopeFull, "")
				return
			}
			if _, err := conn.Write(head[:]); err == nil {
				_, _ = io.Copy(conn, conn)
			}
		}()
	}
}

func assertEcho(t *testing.T, network, address string) {
	t.Helper()
	assertEchoData(t, network, address, []byte("private account "+network+" echo"))
}

func assertEchoData(t *testing.T, network, address string, message []byte) {
	t.Helper()
	conn, err := net.DialTimeout(network, address, 5*time.Second)
	if err != nil {
		t.Fatalf("%s echo dial: %v", network, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(8 * time.Second))
	if _, err := conn.Write(message); err != nil {
		t.Fatal(err)
	}
	reply := make([]byte, len(message))
	if _, err := io.ReadFull(conn, reply); err != nil || !bytes.Equal(message, reply) {
		t.Fatalf("%s echo through real Headscale failed: %v", network, err)
	}
}

func exchangeHost(conn net.Conn, host *nativeProcess, scope wire.CredentialScope, session string) error {
	return exchangeHostThen(conn, host, scope, session, nil)
}

func exchangeHostThen(conn net.Conn, host *nativeProcess, scope wire.CredentialScope, session string, authorized func([]byte) error) error {
	var start kernel.ExchangeStart
	if err := host.call("qdax.host.start", nil, &start); err != nil {
		return err
	}
	var step kernel.ExchangeStep
	for index := range 2 {
		frame, err := readFrame(conn)
		if err != nil {
			return err
		}
		if err := host.call("qdax.host.step", map[string]any{"session": start.Session, "recv": frame}, &step); err != nil {
			return err
		}
		if index == 0 {
			if err := writeFrame(conn, step.Send); err != nil {
				return err
			}
		}
	}
	if step.Decision == nil || step.Decision.Scope != scope || step.Decision.Session != session || step.Decision.Action != "approve" {
		return errors.New("host granted a different session or credential scope")
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return err
	}
	defer clear(key)
	cred := kernel.ExchangeCredential{ID: "26459b6c-4d94-49bc-93f5-9989dbb0f984",
		Key: key, Scope: step.Decision.Scope, ExpiresAt: step.Decision.ExpiresAt}
	var finished kernel.ExchangeStep
	if err := host.call("qdax.host.finish", map[string]any{"session": start.Session, "allow": true, "cred": cred}, &finished); err != nil {
		return err
	}
	if err := writeFrame(conn, finished.Send); err != nil {
		return err
	}
	if authorized != nil {
		return authorized(key)
	}
	return nil
}

func assertQDAX(t *testing.T, viewer *nativeProcess, target, address string) {
	t.Helper()
	result := exchangeViewer(t, viewer, address, map[string]string{"mode": "account", "uuid": target})
	if result.Credential.Scope != wire.ScopeFull || result.Credential.ID != "26459b6c-4d94-49bc-93f5-9989dbb0f984" ||
		len(result.Credential.Key) != 32 {
		t.Fatal("account exchange over the verified tailnet did not grant the session credential")
	}
	clear(result.Credential.Key)
}

func exchangeViewer(t *testing.T, viewer *nativeProcess, address string, input any) *kernel.ExchangeResult {
	t.Helper()
	conn, err := net.DialTimeout("tcp4", address, 5*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(12 * time.Second))
	return exchangeViewerOnConnection(t, viewer, conn, input)
}

func exchangeViewerOnConnection(t *testing.T, viewer *nativeProcess, conn net.Conn, input any) *kernel.ExchangeResult {
	t.Helper()
	if _, err := io.WriteString(conn, wire.ExchangePrefix); err != nil {
		t.Fatal(err)
	}
	var start kernel.ExchangeStart
	viewer.require(t, "qdax.viewer.start", input, &start)
	if err := writeFrame(conn, start.Send); err != nil {
		t.Fatal(err)
	}
	var step kernel.ExchangeStep
	for index := range 2 {
		frame, err := readFrame(conn)
		if err != nil {
			t.Fatal("could not receive the account exchange frame", err)
		}
		viewer.require(t, "qdax.viewer.step", map[string]any{"session": start.Session, "recv": frame}, &step)
		if index == 0 {
			if err := writeFrame(conn, step.Send); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !step.Done || step.Result == nil || !step.Result.OK || step.Result.Credential == nil {
		t.Fatal("native viewer did not receive an authenticated credential")
	}
	return step.Result
}

func readFrame(conn net.Conn) ([]byte, error) {
	var header [2]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return nil, err
	}
	n := int(binary.BigEndian.Uint16(header[:]))
	if n < 1 || n > wire.MaxExchangeFrameBytes {
		return nil, errors.New("invalid exchange frame length")
	}
	frame := make([]byte, n)
	_, err := io.ReadFull(conn, frame)
	return frame, err
}

func writeFrame(conn net.Conn, frame []byte) error {
	if len(frame) < 1 || len(frame) > wire.MaxExchangeFrameBytes {
		return errors.New("invalid outbound exchange frame")
	}
	prefix := binary.BigEndian.AppendUint16(nil, uint16(len(frame)))
	_, err := conn.Write(append(prefix, frame...))
	return err
}

func pinnedPersonalHeadscale(t *testing.T) (string, string) {
	t.Helper()
	upstream, managementKey := os.Getenv("QUIETDESK_HEADSCALE_PERSONAL_URL"), os.Getenv("QUIETDESK_HEADSCALE_PERSONAL_KEY")
	origin, err := url.Parse(upstream)
	if err != nil || origin.Scheme != "https" || origin.Hostname() != "127.0.0.1" || managementKey == "" {
		t.Fatal("test requires the disposable HTTPS personal Headscale")
	}
	roots := x509.NewCertPool()
	pem, err := os.ReadFile(os.Getenv("QUIETDESK_ACCOUNT_HEADSCALE_FIXTURE_CA"))
	if err != nil || !roots.AppendCertsFromPEM(pem) {
		t.Fatal("could not install fixture-local Headscale trust")
	}
	t.Setenv("GODEBUG", strings.TrimPrefix(os.Getenv("GODEBUG")+",x509usefallbackroots=1", ","))
	x509.SetFallbackRoots(roots)
	return upstream, managementKey
}

func secondLineFixture(t *testing.T, f fixture, account string) string {
	t.Helper()
	ctx := t.Context()
	upstream, managementKey := pinnedPersonalHeadscale(t)

	client := headscale.New(upstream, managementKey)
	user, err := client.CreateUser(ctx, "wp09-rss-fixture")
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
	err = f.service.Lines.PutPersonal(ctx, auth.Actor{AccountID: account}, lines.PersonalInput{
		Kind: lines.PersonalHeadscale, Name: "Managed RSS fixture", ControlURL: upstream, Enrollment: "managed",
		APIKey: managementKey, User: user.Name, ManagedConsent: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	list, err := f.service.Lines.ListPersonal(ctx, account)
	if err != nil || len(list.Lines) != 1 || list.Lines[0].Enrollment != "managed" {
		t.Fatal("managed RSS fixture did not publish its production personal line")
	}
	return list.Lines[0].ID
}
