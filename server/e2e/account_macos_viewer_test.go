//go:build headscale

package e2e

import (
	"bytes"
	"context"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/lines"
)

func TestRealMacAccountViewer(t *testing.T) {
	fixture, helper := os.Getenv("QUIETDESK_MACOS_ACCOUNT_VIEWER_CHECK"), os.Getenv("QUIETDESK_ACCOUNT_HELPER")
	if fixture == "" || helper == "" {
		t.Fatal("start the macOS account application checks")
	}
	f := runServer(t)
	upstream, token := os.Getenv("QUIETDESK_HEADSCALE_URL"), os.Getenv("QUIETDESK_HEADSCALE_KEY")
	_, err := f.service.Lines.UpsertInstance(t.Context(), lines.InstanceConfig{APIKey: token, Instance: lines.Instance{
		Name: "macOS viewer fixture", ControlURL: upstream, ManagementURL: upstream,
		MaxAccounts: 8, MaxNodes: 16, Enabled: true,
	}}, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: "mac-viewer-fixture", Password: password}); err != nil {
		t.Fatal(err)
	}
	interfaces, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	var address netip.Addr
	for _, candidate := range interfaces {
		prefix, err := netip.ParsePrefix(candidate.String())
		if err == nil && prefix.Addr().Is4() && prefix.Addr().IsPrivate() {
			address = prefix.Addr()
			break
		}
	}
	if !address.IsValid() {
		t.Fatal("account LAN fixture requires a usable private IPv4 interface")
	}
	root := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, fixture, helper, root, f.url, address.String())
	interop := os.Getenv("QUIETDESK_ACCOUNT_INTEROP") == "1"
	if interop {
		if err := config.Update(t.Context(), f.db, func(s *config.Settings) error {
			s.IDConnect, s.PlatformRelay = true, true
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		const username = "synthetic-outage-other-account"
		if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
		relayAddress, trust := accountIDRelay(t, f)
		other := openKernel(t, f.url, "Synthetic cross-account outage target")
		if err := other.LoginPassword(kernel.PasswordLogin{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
		state := waitSnapshot(t, other.Kernel, func(s kernel.Snapshot) bool {
			return s.Phase == kernel.LoggedIn && s.Server.Features.IDConnect && s.Server.Features.PlatformRelay
		})
		if err := other.SetHost(kernel.HostStatus{Sharing: true, Port: 5908}); err != nil {
			t.Fatal(err)
		}
		ticket, err := other.HostTicket(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		publishRelayHost(t, f, other, ticket, relayAddress, trust)
		command.Env = append(os.Environ(), "QUIETDESK_OUTAGE_OTHER_NID="+strconv.Itoa(state.Device.NID))
	}
	command.Stdin = strings.NewReader(password + "\n")
	var logs bytes.Buffer
	command.Stdout, command.Stderr = &logs, &logs
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- command.Wait() }()
	if interop {
		ticker := time.NewTicker(25 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case err := <-done:
				t.Fatalf("macOS fixture quit before the outage: %v\n%s", err, logs.String())
			case <-ticker.C:
				if _, err := os.Stat(filepath.Join(root, "request-outage")); os.IsNotExist(err) {
					continue
				} else if err != nil {
					cancel()
					<-done
					t.Fatal(err)
				}
				f.http.CloseClientConnections()
				f.http.Close()
			case <-ctx.Done():
				<-done
				t.Fatalf("macOS fixture did not request the outage: %v\n%s", ctx.Err(), logs.String())
			}
			break
		}
	}
	err = <-done
	if err != nil {
		t.Fatalf("macOS account viewer fixture: %v\n%s", err, logs.String())
	}
	t.Logf("%s", logs.String())
}
