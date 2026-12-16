//go:build headscale

package lines

import (
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"quietdesk/server/internal/headscale"
)

func TestHeadscaleIntegration(t *testing.T) {
	origin, key := os.Getenv("QUIETDESK_HEADSCALE_URL"), os.Getenv("QUIETDESK_HEADSCALE_KEY")
	if origin == "" || key == "" {
		t.Fatal("run the Headscale integration test via run-account-headscale-checks.sh")
	}
	ctx := t.Context()
	s, db := serviceFixture(t)
	i, err := s.UpsertInstance(ctx, InstanceConfig{Instance: Instance{
		Name: "Real fixture", ControlURL: "https://public.example.test", ManagementURL: origin,
		MaxAccounts: 10, MaxNodes: 10, Enabled: true, GrantsEnabled: true, MaxActiveGrants: 4}, APIKey: key}, false)
	if err != nil {
		t.Fatal(err)
	}
	client := headscale.New(origin, key)
	policy, err := client.Policy(ctx)
	if err != nil || policy.Text != `{"acls":[]}` {
		t.Fatal("new server did not retain deny-all", err)
	}
	device := addDevice(t, db, 11)
	enrolled, err := s.Enroll(ctx, device)
	if err != nil || enrolled.Mode != "authKey" || enrolled.AuthKey == "" || enrolled.ControlURL != i.ControlURL ||
		enrolled.ExpiresAt < time.Now().Add(9*time.Minute).Unix() {
		t.Fatal("Headscale did not mint the required short-lived key", err)
	}
	policy, err = client.Policy(ctx)
	if err != nil || !strings.Contains(policy.Text, "qd-0000000b0a11@:*") {
		t.Fatal("explicit per-user policy was not installed", err)
	}
	i.Isolation = AutogroupSelf
	if _, err := s.UpsertInstance(ctx, InstanceConfig{Instance: i}, false); err != nil {
		t.Fatal(err)
	}
	version, err := s.SetGrants(ctx, i.ID, []Grant{{
		ID: "fixture", Source: netip.MustParseAddr("100.64.0.4"), Target: netip.MustParseAddr("100.64.0.8"), Port: 5908,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WaitForPolicy(ctx, i.ID, version); err != nil {
		t.Fatal(err)
	}
	policy, err = client.Policy(ctx)
	desired := `{"acls":[{"action":"accept","src":["autogroup:member"],"dst":["autogroup:self:*"]},{"action":"accept","src":["100.64.0.4"],"dst":["100.64.0.8:5908"]}]}`
	if err != nil || policy.Text != desired {
		t.Fatal("combined self-isolation and temporary rule did not round trip", err)
	}
	if _, err := s.SetInstanceEnabled(ctx, i.ID, false); err != nil {
		t.Fatal(err)
	}
	if policy, err := client.Policy(ctx); err != nil || policy.Text != `{"acls":[]}` || s.SessionGrantApplied(i.ID, "fixture") {
		t.Fatal("disabling failed to remove self-access and the temporary grant", err)
	}
	if _, err := s.SetInstanceEnabled(ctx, i.ID, true); err != nil {
		t.Fatal(err)
	}
	if policy, err := client.Policy(ctx); err != nil || policy.Text != `{"acls":[{"action":"accept","src":["autogroup:member"],"dst":["autogroup:self:*"]}]}` {
		t.Fatal("re-enabling must restore self-access without restoring the temporary grant", err)
	}
	if _, err := db.ExecContext(ctx, "DELETE FROM accounts WHERE id=?", device.AccountID); err != nil {
		t.Fatal(err)
	}
	if err := s.Clean(ctx); err != nil {
		t.Fatal("upstream cleanup failed", err)
	}
	users, err := client.Users(ctx, "qd-0000000b0a11")
	if err != nil || len(users) != 0 {
		t.Fatal("the account still had a Headscale user", err)
	}
	if err := s.WaitForPolicy(ctx, i.ID, s.schedule(i.ID, nil, false)); err != nil {
		t.Fatal("policy rewrite after account deletion did not complete", err)
	}
	policy, err = client.Policy(ctx)
	if err != nil || policy.Text != `{"acls":[]}` {
		t.Fatal("deleting the last account did not restore deny-all", err)
	}
}
