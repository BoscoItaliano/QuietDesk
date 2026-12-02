package e2e

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/config"
)

type macAssistProcess struct {
	t      *testing.T
	cmd    *exec.Cmd
	input  io.WriteCloser
	output chan string
}

func startMacAssist(t *testing.T, path string, args ...string) macAssistProcess {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Env = append(os.Environ(), "QUIETDESK_ASSIST_GUEST_FIXTURE=1")
	cmd.Stderr = os.Stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 64)
	go func() {
		defer close(lines)
		scanner := bufio.NewScanner(output)
		for scanner.Scan() {
			lines <- scanner.Text()
		}
	}()
	t.Cleanup(func() {
		cancel()
		_ = input.Close()
		if cmd.ProcessState == nil {
			_ = cmd.Wait()
		}
	})
	return macAssistProcess{t, cmd, input, lines}
}

func (p macAssistProcess) send(value string) {
	p.t.Helper()
	if _, err := fmt.Fprintln(p.input, value); err != nil {
		p.t.Fatal(err)
	}
}

func (p macAssistProcess) next() string {
	p.t.Helper()
	select {
	case line, ok := <-p.output:
		if !ok {
			p.t.Fatal("Mac assistance fixture exited prematurely")
		}
		return line
	case <-time.After(15 * time.Second):
		p.t.Fatal("Timed out waiting for Mac assistance fixture")
		return ""
	}
}

func (p macAssistProcess) expect(want string) {
	p.t.Helper()
	if got := p.next(); got != want {
		p.t.Fatalf("fixture state = %q, want %q", got, want)
	}
}

func TestTemporaryAssistMacGuest(t *testing.T) {
	path := os.Getenv("QUIETDESK_ASSIST_TEST_MAC")
	if path == "" {
		t.Skip("Mac guest synthetic desktop fixture")
	}
	f := runServer(t)
	if err := config.Update(t.Context(), f.db, func(s *config.Settings) error { s.TemporaryAssist = true; return nil }); err != nil {
		t.Fatal(err)
	}
	accountIDRelay(t, f)
	const technician = "mac-assist-technician"
	if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: technician, Password: password}); err != nil {
		t.Fatal(err)
	}
	tech := openKernel(t, f.url, "Mac technician fixture")
	if err := tech.LoginPassword(kernel.PasswordLogin{Username: technician, Password: password}); err != nil {
		t.Fatal(err)
	}
	waitSnapshotWithin(t, tech.Kernel, 20*time.Second, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
	request := func(action wire.AssistAction, invite string) wire.AssistStatusResponse {
		t.Helper()
		reply, err := tech.AssistDevice(t.Context(), wire.AssistRequest{Action: action, Invite: invite})
		if err != nil {
			t.Fatal(err)
		}
		return reply
	}
	waitStatus := func(action wire.AssistAction, invite string, accept func(wire.AssistStatusResponse) bool) wire.AssistStatusResponse {
		t.Helper()
		until := time.Now().Add(10 * time.Second)
		for time.Now().Before(until) {
			if reply := request(action, invite); accept(reply) {
				return reply
			}
			time.Sleep(180 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", action)
		return wire.AssistStatusResponse{}
	}
	start := func(server string, code ...string) macAssistProcess {
		t.Helper()
		args := []string{"guest", server, os.Getenv("QUIETDESK_ASSIST_TEST_GUEST"), os.Getenv("QUIETDESK_ASSIST_TEST_FRAME")}
		return startMacAssist(t, path, append(args, code...)...)
	}

	for _, terminal := range []wire.AssistState{wire.AssistDenied, wire.AssistRevoked} {
		create, err := kernel.NewAssistInvitation()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tech.AssistDevice(t.Context(), create); err != nil {
			t.Fatal(err)
		}
		guest := start(f.url, create.Code)
		guest.expect(technician)
		if terminal == wire.AssistDenied {
			guest.send("deny")
			guest.expect("求助者拒绝了邀请")
		} else {
			request(wire.AssistClose, create.Invite)
			guest.expect("邀请已撤回")
		}
		if result := request(wire.AssistStatus, create.Invite); result.State != terminal || result.Handoff != nil {
			t.Fatalf("expected terminal invitation %s, got %s", terminal, result.State)
		}
		_ = guest.input.Close()
		if err := guest.cmd.Wait(); err != nil {
			t.Fatal(err)
		}
	}
	t.Log("PASS technician-created invitations can be claimed, denied or withdrawn without capture")

	origin, err := url.Parse(f.url)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(origin)
	var offline atomic.Bool
	outer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			conn, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				_ = conn.Close()
			}
			return
		}
		proxy.ServeHTTP(w, r)
	}))
	defer outer.Close()
	for _, loseNetwork := range []bool{false, true} {
		guest := start(outer.URL)
		code := guest.next()
		claim, err := tech.AssistDevice(t.Context(), wire.AssistRequest{Action: wire.AssistClaim, Code: code})
		if err != nil || claim.State != wire.AssistConfirmation {
			t.Fatalf("could not claim guest invitation: %v", err)
		}
		guest.expect(technician)
		guest.send("blocked")
		guest.expect("blocked")
		if before := request(wire.AssistHandoff, claim.Invite); before.Handoff != nil {
			t.Fatal("handoff was available before local screen permission and approval")
		}
		guest.send("view")
		route := waitStatus(wire.AssistHandoff, claim.Invite, func(reply wire.AssistStatusResponse) bool { return reply.Handoff != nil })
		// The viewer app retries briefly while the host registers its relay listener.
		time.Sleep(750 * time.Millisecond)
		viewer := startMacAssist(t, path, "viewer")
		encoded, err := json.Marshal(route.Handoff)
		if err != nil {
			t.Fatal(err)
		}
		viewer.send(string(encoded))
		viewer.expect("view")
		guest.expect("capture")
		viewer.expect("first-frame")
		waitStatus(wire.AssistStatus, claim.Invite, func(reply wire.AssistStatusResponse) bool { return reply.State == wire.AssistActive })

		viewer.send("5")
		viewer.send("barrier")
		guest.expect("barrier")
		guest.send("toggle")
		viewer.expect("control")
		viewer.send("6")
		guest.expect("input-6")
		guest.send("toggle")
		guest.expect("released")
		viewer.expect("view")
		viewer.send("7")
		viewer.send("barrier")
		guest.expect("barrier")

		if loseNetwork {
			offline.Store(true)
			guest.expect("stopped")
			if got := guest.next(); !strings.Contains(got, "授权已过期") {
				t.Fatalf("lost lease did not end the session: %q", got)
			}
			_ = guest.input.Close()
		} else {
			guest.send("end")
			guest.expect("stopped")
		}
		viewer.expect("disconnected")
		guest.expect("exit")
		if err := guest.cmd.Wait(); err != nil {
			t.Fatal(err)
		}
		viewer.send("stop")
		if err := viewer.cmd.Wait(); err != nil {
			t.Fatal(err)
		}
		if !loseNetwork {
			waitStatus(wire.AssistStatus, claim.Invite, func(reply wire.AssistStatusResponse) bool { return reply.State == wire.AssistEnded })
			if reused, err := tech.AssistDevice(t.Context(), wire.AssistRequest{Action: wire.AssistClaim, Code: code}); err == nil && reused.State.Live() {
				t.Fatal("ended guest invitation became live again")
			}
		}
	}
	t.Log("PASS synthetic video reached the Swift viewer, view-only ignored input, control allowed input, withdrawal released keys, and end or lease lapse disconnected both processes")
}
