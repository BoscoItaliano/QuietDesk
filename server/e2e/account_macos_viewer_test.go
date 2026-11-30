//go:build headscale

package e2e

import (
	"net"
	"net/netip"
	"os"
	"os/exec"
	"strings"
	"testing"

	"quietdesk/server/internal/accounts"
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
	command := exec.CommandContext(t.Context(), fixture, helper, t.TempDir(), f.url, address.String())
	command.Stdin = strings.NewReader(password + "\n")
	logs, err := command.CombinedOutput()
	if err != nil {
		t.Fatalf("macOS account viewer fixture: %v\n%s", err, logs)
	}
	t.Logf("%s", logs)
}
