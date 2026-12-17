package e2e

import (
	"bytes"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/config"
)

func TestPlatformRelayReinstallWithoutRestart(t *testing.T) {
	f := runServer(t)
	if err := config.Update(t.Context(), f.db, func(s *config.Settings) error {
		s.IDConnect, s.PlatformRelay = true, true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"relay-owner", "relay-guest"} {
		if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: name, Password: password}); err != nil {
			t.Fatal(err)
		}
	}
	address, trust := namedAccountRelay(t, f, "rold")
	login := func(device, user string) installation {
		t.Helper()
		client := openKernel(t, f.url, device)
		if err := client.LoginPassword(kernel.PasswordLogin{Username: user, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, client.Kernel, func(s kernel.Snapshot) bool {
			return s.Phase == kernel.LoggedIn && s.Server.Features.PlatformRelay && s.Server.Features.IDConnect
		})
		return client
	}
	host := login("Synthetic relay host", "relay-owner")
	viewer := login("Synthetic relay viewer", "relay-owner")
	guest := login("Synthetic ID viewer", "relay-guest")
	if err := host.SetHost(kernel.HostStatus{Sharing: true, Port: 5908}); err != nil {
		t.Fatal(err)
	}
	initial, err := host.HostTicket(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	publishRelayHost(t, f, host, initial, address, trust)
	device := host.Snapshot().Device
	waitRoutes := func(ticket kernel.HostRelayTicket) {
		t.Helper()
		waitIDCondition(t, "same-account relay route", func() bool {
			plan, err := viewer.RouteBatch(t.Context(), device.UUID, true, "relay")
			return err == nil && len(plan.Routes) == 1 && plan.Routes[0].RelayRoute != nil &&
				plan.Routes[0].Node == ticket.Node && plan.Routes[0].Endpoint == ticket.Endpoint
		})
	}
	waitRoutes(initial)
	waitAvailable := func(available bool) {
		t.Helper()
		for _, client := range []installation{host, viewer, guest} {
			waitSnapshot(t, client.Kernel, func(s kernel.Snapshot) bool {
				return s.Phase == kernel.LoggedIn && s.Server.Features.PlatformRelay == available &&
					s.Server.Features.IDConnect == available
			})
		}
	}
	previous := initial
	for _, id := range []string{"rnew", "rnew"} {
		previousEpoch := host.Snapshot().RelayEpoch
		if err := f.service.Relay.Delete(t.Context(), previous.Node); err != nil {
			t.Fatal(err)
		}
		waitAvailable(false)
		if _, err := host.HostTicket(t.Context()); err == nil {
			t.Fatal("deleted relay still yielded a host ticket")
		}
		started := time.Now()
		address, trust = namedAccountRelay(t, f, id)
		waitAvailable(true)
		next, err := host.HostTicket(t.Context())
		if err != nil || next.Node != id || next.Endpoint != "tls://"+address || next.Endpoint == previous.Endpoint ||
			!bytes.Equal(next.OwnerKey, initial.OwnerKey) {
			t.Fatalf("stale registration after reinstall, node=%s err=%v", next.Node, err)
		}
		publishRelayHost(t, f, host, next, address, trust)
		if err := host.RelayHostStatusAtEpoch(previous.Node, false, false, &previousEpoch); err == nil {
			t.Fatal("late callback from the old registration was accepted")
		}
		waitRoutes(next)
		plan, err := guest.RoutesByNID(t.Context(), device.NID, true)
		if err != nil || plan.Mode != "code" {
			t.Fatalf("ID route after reinstall: %v", err)
		}
		requireRelayUDP(t, plan, id)
		if plan.Routes[0].Endpoint != next.Endpoint {
			t.Fatal("ID route retained the previous relay address")
		}
		if err := guest.EndIDSession(t.Context(), plan.Session, wire.SessionFailed, 0); err != nil {
			t.Fatal(err)
		}
		t.Logf("recovered both routes with the same running kernels in %v (reused node ID: %v)", time.Since(started), id == previous.Node)
		previous = next
	}
}
