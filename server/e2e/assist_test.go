package e2e

import (
	"crypto/rand"
	"crypto/tls"
	"io"
	"net"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	protocol "quietdesk/relay"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/config"
)

func TestTemporaryAssistKernelsUseScopedRelayHandoff(t *testing.T) {
	f := runServer(t)
	if err := config.Update(t.Context(), f.db, func(s *config.Settings) error { s.TemporaryAssist = true; return nil }); err != nil {
		t.Fatal(err)
	}
	address, trust := accountIDRelay(t, f)
	const username = "assist-tech"
	if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: username, Password: password}); err != nil {
		t.Fatal(err)
	}
	tech := openKernel(t, f.url, "Technician fixture")
	if err := tech.LoginPassword(kernel.PasswordLogin{Username: username, Password: password}); err != nil {
		t.Fatal(err)
	}
	device := waitSnapshotWithin(t, tech.Kernel, 20*time.Second, func(s kernel.Snapshot) bool {
		return s.Phase == kernel.LoggedIn && s.Server.Features.TemporaryAssist
	}).Device.UUID
	host := openKernel(t, f.url, "Guest fixture")
	guest, err := host.NewAssistGuest()
	if err != nil {
		t.Fatal(err)
	}
	defer guest.Close()
	create, err := kernel.NewAssistInvitation()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := guest.Request(t.Context(), create); err != nil {
		t.Fatal(err)
	}
	if claim, err := tech.AssistDevice(t.Context(), wire.AssistRequest{Action: wire.AssistClaim, Code: create.Code}); err != nil ||
		claim.State != wire.AssistConfirmation {
		t.Fatalf("claim failed: %v", err)
	}
	req := wire.AssistRequest{Action: wire.AssistHandoff, Invite: create.Invite}
	if before, err := tech.AssistDevice(t.Context(), req); err != nil || before.Handoff != nil {
		t.Fatalf("claim exposed a route without host approval: %v", err)
	}
	decision := wire.AssistRequest{Action: wire.AssistDecide, Invite: req.Invite, Decision: wire.AssistView}
	if result, err := guest.Request(t.Context(), decision); err != nil || result.State != wire.AssistApproved {
		t.Fatalf("host approval failed: %v", err)
	}
	view, err := tech.AssistDevice(t.Context(), req)
	if err != nil || view.Handoff == nil || view.Permission != wire.AssistView || view.Lease <= 0 {
		t.Fatalf("viewer lease missing: %v", err)
	}
	server, err := guest.Request(t.Context(), req)
	if err != nil || server.Handoff == nil || server.Permission != view.Permission ||
		server.Handoff.Session != view.Handoff.Session || server.Handoff.Password != view.Handoff.Password ||
		server.Handoff.Relay.DeviceID == device || server.Handoff.Relay.DeviceID != view.Handoff.Relay.DeviceID ||
		server.Handoff.Relay.Ticket == view.Handoff.Relay.Ticket {
		t.Fatalf("roles did not receive scoped handoff materials: %v", err)
	}
	connect := func() net.Conn {
		t.Helper()
		conn, err := tls.Dial("tcp", address, trust)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
			t.Fatal(err)
		}
		return conn
	}
	send := func(conn net.Conn, msg protocol.Message) {
		t.Helper()
		if err := protocol.WriteMessage(conn, msg); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(conn net.Conn, op string) protocol.Message {
		t.Helper()
		msg, err := protocol.ReadMessage(conn)
		if err != nil || msg.Op != op {
			t.Fatalf("expected relay operation %s, got %s (%v)", op, msg.Op, err)
		}
		return msg
	}
	hostTicket, viewerTicket := server.Handoff.Relay, view.Handoff.Relay
	owner := make([]byte, 32)
	if _, err := rand.Read(owner); err != nil {
		t.Fatal(err)
	}
	other := connect()
	send(other, protocol.Message{Op: "connect", DeviceID: device, Ticket: &viewerTicket.Ticket})
	if denied := expect(other, "error"); denied.Error != "unauthorized" {
		t.Fatal("temporary viewer ticket was accepted for an account device")
	}
	registration := connect()
	send(registration, protocol.Message{Op: "register", DeviceID: hostTicket.DeviceID, Ticket: &hostTicket.Ticket, OwnerKey: owner})
	registered := expect(registration, "registered")
	viewer := connect()
	send(viewer, protocol.Message{Op: "connect", DeviceID: viewerTicket.DeviceID, Ticket: &viewerTicket.Ticket})
	incoming := expect(registration, "incoming")
	peer := connect()
	send(peer, protocol.Message{Op: "accept", DeviceID: hostTicket.DeviceID, Ticket: &hostTicket.Ticket,
		CircuitID: incoming.CircuitID, Registration: registered.Registration})
	expect(viewer, "ready")
	expect(peer, "ready")
	if _, err := viewer.Write([]byte("fixture")); err != nil {
		t.Fatal(err)
	}
	var data [7]byte
	if _, err := io.ReadFull(peer, data[:]); err != nil || string(data[:]) != "fixture" {
		t.Fatalf("temporary relay stream did not deliver the fixture: %v", err)
	}
	if reply, err := guest.Request(t.Context(), wire.AssistRequest{Action: wire.AssistConnected, Invite: req.Invite}); err != nil ||
		reply.State != wire.AssistActive || reply.Lease <= 0 {
		t.Fatalf("host could not report the connected session: %v", err)
	}
	if _, err := guest.Request(t.Context(), wire.AssistRequest{Action: wire.AssistClose, Invite: req.Invite}); err != nil {
		t.Fatal(err)
	}
	if reply, err := tech.AssistDevice(t.Context(), req); err != nil || reply.State != wire.AssistEnded || reply.Handoff != nil || reply.Lease != 0 {
		t.Fatalf("viewer did not observe the host's end: %v", err)
	}
	var remaining int
	if err := f.db.QueryRow("SELECT count(*) FROM assist_sessions WHERE handoff IS NOT NULL").Scan(&remaining); err != nil || remaining != 0 {
		t.Fatal("settled assistance retained live handoff credentials")
	}
}
