package e2e

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"

	"golang.org/x/sys/unix"
	"quietdesk/server/internal/accounts"
)

// The Wine runner uses a fresh container with no network and grants NET_ADMIN
// so these synthetic LAN addresses can exist on its loopback interface.
func TestNativeAccountFailoverFixture(t *testing.T) {
	if os.Getenv("QUIETDESK_ACCOUNT_FAILOVER_FIXTURE") != "1" {
		t.Skip("started explicitly by the native account failover runner")
	}
	interfaces, err := os.ReadDir("/sys/class/net")
	if err != nil || len(interfaces) != 1 || interfaces[0].Name() != "lo" {
		t.Fatal("fixture requires a loopback-only network namespace")
	}
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM|unix.SOCK_CLOEXEC, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	for i, name := range []string{"lo:qda", "lo:qdb"} {
		request, err := unix.NewIfreq(name)
		if err == nil {
			err = request.SetInet4Addr([]byte{198, 18, 0, byte(i + 1)})
		}
		if err == nil {
			err = unix.IoctlIfreq(fd, unix.SIOCSIFADDR, request)
		}
		if err != nil {
			t.Fatal(err)
		}
	}

	input := bufio.NewScanner(os.Stdin)
	if !input.Scan() || input.Text() == "" {
		t.Fatal("missing synthetic fixture password")
	}
	f, fingerprint := pinnedAccountFixture(t)
	for _, username := range []string{"fixture-account", "fixture-outsider"} {
		_, err := f.service.Accounts.CreateAccount(t.Context(), accounts.NewAccount{
			Username: username, Password: input.Text(),
		}, "user", "127.0.0.1")
		if err != nil {
			t.Fatal("could not create synthetic account")
		}
	}
	if err := json.NewEncoder(os.Stdout).Encode(map[string]string{
		"type": "ready", "origin": f.url, "fingerprint": fingerprint,
	}); err != nil {
		t.Fatal(err)
	}
	// The runner keeps stdin open for the lifetime of the test.
	input.Scan()
}
