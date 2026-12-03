package e2e

import (
	"bufio"
	"bytes"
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
	"strconv"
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
	if err := config.Update(t.Context(), f.db, func(s *config.Settings) error {
		s.TemporaryAssist = true
		// openKernel accelerates its background refreshes; keep the invitation budget at its default.
		s.Limits.DeviceAPI = config.Bucket{Count: 6000, Seconds: 60}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	accountIDRelay(t, f)
	login := func(username string) installation {
		t.Helper()
		if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
		client := openKernel(t, f.url, username)
		if err := client.LoginPassword(kernel.PasswordLogin{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshotWithin(t, client.Kernel, 20*time.Second, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
		return client
	}
	const technician, otherTechnician = "mac-assist-technician", "mac-assist-other"
	first, second := login(technician), login(otherTechnician)
	tech := first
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
	newInvitation := func() wire.AssistRequest {
		t.Helper()
		create, err := kernel.NewAssistInvitation()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tech.AssistDevice(t.Context(), create); err != nil {
			t.Fatal(err)
		}
		return create
	}

	for _, choice := range []string{"deny", "withdraw", "cancel-picker", "cancel-shortcut-picker"} {
		terminal := wire.AssistRevoked
		create := newInvitation()
		guest := start(f.url, create.Code)
		guest.expect(technician)
		switch choice {
		case "deny":
			terminal = wire.AssistDenied
			guest.send("deny")
			guest.expect("求助者拒绝了邀请")
		case "withdraw":
			request(wire.AssistClose, create.Invite)
			guest.expect("邀请已撤回")
		case "cancel-picker", "cancel-shortcut-picker":
			if choice == "cancel-shortcut-picker" {
				guest.send("open-approved-app")
				guest.expect("synthetic-app-launched")
			} else {
				guest.send("choose-window")
			}
			guest.expect("picking-window")
			if reply := request(wire.AssistStatus, create.Invite); reply.State != wire.AssistConfirmation {
				t.Fatalf("picker must complete before local approval, got %s", reply.State)
			}
			guest.send("cancel-picker")
			guest.expect("synthetic picker canceled")
			waitStatus(wire.AssistStatus, create.Invite, func(reply wire.AssistStatusResponse) bool {
				return reply.State == terminal
			})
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

	old := newInvitation()
	guest := start(f.url, old.Code)
	guest.expect(technician)
	guest.send("choose-window")
	guest.expect("picking-window")
	request(wire.AssistClose, old.Invite)
	guest.expect("邀请已撤回")
	guest.send("check-no-capture")
	guest.expect("no-capture")
	if reply := request(wire.AssistHandoff, old.Invite); reply.State != wire.AssistRevoked || reply.Handoff != nil {
		t.Fatalf("withdrawn picker invitation was not revoked without handoff: %s", reply.State)
	}
	tech = second
	replacement := newInvitation()
	guest.send("restart " + replacement.Code)
	guest.expect(otherTechnician)
	guest.send("choose-window")
	guest.expect("picking-window")
	guest.send("lose-old-window")
	guest.expect("stale-source-ignored")
	guest.send("select-old-window")
	guest.expect("stale-window-stopped")
	if reply := request(wire.AssistHandoff, replacement.Invite); reply.State != wire.AssistConfirmation || reply.Handoff != nil {
		t.Fatalf("old picker changed the replacement invitation: %s", reply.State)
	}
	guest.send("check-no-capture")
	guest.expect("no-capture")
	guest.send("cancel-picker")
	guest.expect("synthetic picker canceled")
	if err := guest.cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	waitStatus(wire.AssistHandoff, replacement.Invite, func(reply wire.AssistStatusResponse) bool {
		return reply.State == wire.AssistRevoked && reply.Handoff == nil
	})
	tech = first
	t.Log("PASS old source termination and late selection left a replacement invitation pending on the same Swift guest")

	origin, err := url.Parse(f.url)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(origin)
	const (
		changeProvider = iota + 1
		changeTechnician
	)
	var identityChange atomic.Int32
	proxy.ModifyResponse = func(res *http.Response) error {
		change := identityChange.Load()
		if change == 0 || res.StatusCode != http.StatusOK || res.Request.URL.Path != wire.APIPrefix+wire.AssistGuestPath {
			return nil
		}
		defer res.Body.Close()
		var reply wire.AssistStatusResponse
		if err := json.NewDecoder(res.Body).Decode(&reply); err != nil {
			return err
		}
		if reply.State == wire.AssistConfirmation {
			if change == changeProvider {
				reply.Provider = "Synthetic replacement provider"
			} else {
				reply.Technician = otherTechnician
			}
		}
		body, err := json.Marshal(reply)
		if err != nil {
			return err
		}
		res.Body = io.NopCloser(bytes.NewReader(body))
		res.ContentLength = int64(len(body))
		res.Header.Set("Content-Length", strconv.Itoa(len(body)))
		return nil
	}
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
	for _, change := range []int32{changeProvider, changeTechnician} {
		create := newInvitation()
		guest := start(outer.URL, create.Code)
		guest.expect(technician)
		guest.send("choose-window")
		guest.expect("picking-window")
		identityChange.Store(change)
		guest.expect("服务组织或技术员已更换，请重新发起窗口协助")
		identityChange.Store(0)
		guest.send("select-window")
		guest.expect("window-stopped")
		guest.send("check-no-capture")
		guest.expect("no-capture")
		_ = guest.input.Close()
		if err := guest.cmd.Wait(); err != nil {
			t.Fatal(err)
		}
		waitStatus(wire.AssistHandoff, create.Invite, func(reply wire.AssistStatusResponse) bool {
			return reply.State == wire.AssistRevoked && reply.Handoff == nil
		})
	}
	t.Log("PASS a changed provider or technician ended pending window selection and discarded the late result without capture or handoff")

	// Run a fresh guest process after the offline lease expires.
	for _, ending := range []string{"offline", "revoke-screen", "end", "lose-window", "end-window", "legacy-window"} {
		window := ending == "lose-window" || ending == "end-window" || ending == "legacy-window"
		offline.Store(false)
		guest := start(outer.URL)
		code := guest.next()
		type claimResult struct {
			client installation
			name   string
			reply  wire.AssistStatusResponse
			err    error
		}
		results := make(chan claimResult, 2)
		gate := make(chan struct{})
		claimCode := func(client installation, name string) {
			<-gate
			reply, err := client.AssistDevice(t.Context(), wire.AssistRequest{Action: wire.AssistClaim, Code: code})
			results <- claimResult{client, name, reply, err}
		}
		go claimCode(first, technician)
		go claimCode(second, otherTechnician)
		close(gate)
		winner, loser := <-results, <-results
		if winner.err != nil {
			winner, loser = loser, winner
		}
		if winner.err != nil || winner.reply.State != wire.AssistConfirmation ||
			loser.err == nil || kernel.PublicError(loser.err).Code != kernel.ErrNotFound.Code {
			t.Fatalf("%s: expected one confirmation and one unavailable code: %s, %v (retry %ds), %v (retry %ds)",
				ending, winner.reply.State, winner.err, kernel.AssistRetryAfter(winner.err), loser.err, kernel.AssistRetryAfter(loser.err))
		}
		tech = winner.client
		claim := winner.reply
		guest.expect(winner.name)
		guest.send("blocked")
		guest.expect("blocked")
		if before := request(wire.AssistHandoff, claim.Invite); before.Handoff != nil {
			t.Fatal("handoff was available before local screen permission and approval")
		}
		if window {
			if ending == "lose-window" || ending == "legacy-window" {
				guest.send("open-approved-app")
				guest.expect("synthetic-app-launched")
			} else {
				guest.send("choose-window")
			}
			guest.expect("picking-window")
			guest.send("select-window")
		} else {
			guest.send("view")
		}
		route := waitStatus(wire.AssistHandoff, claim.Invite, func(reply wire.AssistStatusResponse) bool { return reply.Handoff != nil })
		// The viewer app retries briefly while the host registers its relay listener.
		time.Sleep(750 * time.Millisecond)
		viewerMode := "viewer"
		if ending == "legacy-window" {
			viewerMode = "viewer-without-permissions"
		}
		viewer := startMacAssist(t, path, viewerMode)
		encoded, err := json.Marshal(route.Handoff)
		if err != nil {
			t.Fatal(err)
		}
		viewer.send(string(encoded))
		if ending == "legacy-window" {
			viewer.expect("legacy-hello")
			guest.expect("window-stopped")
			guest.expect("技术员客户端不支持临时协助授权")
			viewer.expect("disconnected")
			_ = guest.input.Close()
			viewer.send("stop")
			if err := guest.cmd.Wait(); err != nil {
				t.Fatal(err)
			}
			if err := viewer.cmd.Wait(); err != nil {
				t.Fatal(err)
			}
			continue
		}
		viewer.expect("view")
		if window {
			guest.expect("window-capture")
		} else {
			guest.expect("capture")
		}
		viewer.expect("first-frame")
		waitStatus(wire.AssistStatus, claim.Invite, func(reply wire.AssistStatusResponse) bool { return reply.State == wire.AssistActive })
		for _, action := range []wire.AssistAction{wire.AssistHandoff, wire.AssistClose} {
			if _, err := loser.client.AssistDevice(t.Context(), wire.AssistRequest{Action: action, Invite: claim.Invite}); err == nil ||
				kernel.PublicError(err).Code != kernel.ErrNotFound.Code {
				t.Fatalf("other account could access active invitation via %s: %v", action, err)
			}
		}

		viewer.send("5")
		viewer.send("barrier")
		guest.expect("barrier")
		guest.send("toggle")
		if !window {
			viewer.expect("control")
			viewer.send("6")
			guest.expect("input-6")
			guest.send("toggle")
			guest.expect("released")
			viewer.expect("view")
		}
		viewer.send("7")
		viewer.send("barrier")
		guest.expect("barrier")

		switch ending {
		case "offline":
			offline.Store(true)
			guest.expect("stopped")
			if got := guest.next(); !strings.Contains(got, "授权已过期") {
				t.Fatalf("lost lease did not end the session: %q", got)
			}
			_ = guest.input.Close()
		case "revoke-screen":
			guest.send(ending)
			guest.expect("stopped")
			guest.expect("屏幕录制权限已撤回")
		case "end":
			guest.send("end")
			guest.expect("stopped")
		case "lose-window":
			guest.send("lose-window")
			guest.expect("window-stopped")
			guest.expect("synthetic selected window lost")
		case "end-window":
			guest.send("end")
			guest.expect("window-stopped")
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
		if ending != "offline" {
			waitStatus(wire.AssistStatus, claim.Invite, func(reply wire.AssistStatusResponse) bool { return reply.State == wire.AssistEnded })
			if reused, err := tech.AssistDevice(t.Context(), wire.AssistRequest{Action: wire.AssistClaim, Code: code}); err == nil && reused.State.Live() {
				t.Fatal("ended guest invitation became live again")
			}
		}
	}
	t.Log("PASS one technician won each simultaneous claim, the other account could neither join nor end it, and a fresh code connected after offline lease expiry")
	t.Log("PASS the Swift viewer decoded video, control withdrawal released keys, and screen permission withdrawal, normal end, or lease lapse disconnected both processes")
	t.Log("PASS synthetic single-window selection held approval until picked, forwarded its fixture frame, rejected input, and terminated on picker cancellation, source loss or local end")
}
