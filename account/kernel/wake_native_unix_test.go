//go:build darwin || linux

package kernel

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"quietdesk/account/wire"
)

func TestWakeNativeRelayUsesLocalSubnetAndOneSignedReceipt(t *testing.T) {
	credential, err := NewMachineIdentity()
	if err != nil {
		t.Fatal(err)
	}
	key := ed25519.NewKeyFromSeed(credential.Seed)
	const site = "10000000-0000-4000-8000-000000000001"
	const jobID = "20000000-0000-4000-8000-000000000001"
	const target = "30000000-0000-4000-8000-000000000001"
	const mac = "02:11:22:33:44:55"
	job := wire.WakeJob{ID: jobID, Site: site, Proxy: credential.UUID, ProxyVersion: 1, State: wire.WakeClaimed, Target: target}
	var claims, receipts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		headers, headerErr := wire.ReadRequestHeaders(r.Header)
		if err != nil || headerErr != nil || r.URL.Path != wire.APIPrefix+wire.WakeRuntimePath ||
			wire.VerifyRequest(r.Method, r.RequestURI, body, headers, key.Public().(ed25519.PublicKey), time.Now()) != nil {
			t.Error("missing valid signed Wake runtime request")
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req wire.WakeRuntimeRequest
		if err := json.Unmarshal(body, &req); err != nil || req.Site != site || req.Version != 1 {
			t.Error("invalid wake request")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		var reply wire.WakeRuntimeReply
		if req.ID == "" {
			switch claims.Add(1) {
			case 1, 4:
				reply = wire.WakeRuntimeReply{Job: &job, MAC: mac, BudgetMillis: wire.WakeGrantMillis}
			case 3:
				time.Sleep(15 * time.Millisecond)
				reply = wire.WakeRuntimeReply{Job: &job, MAC: mac, BudgetMillis: 1}
			}
		} else {
			receipts.Add(1)
			if req.ID != jobID || req.Reason != "" {
				t.Errorf("unexpected relay receipt %+v", req)
			}
			sent := job
			sent.State = wire.WakeSent
			reply.Job = &sent
		}
		jsonReply(w, http.StatusOK, reply)
	}))
	defer server.Close()
	work, cancelWork := context.WithCancel(t.Context())
	defer cancelWork()
	k := Kernel{client: newAPIClient(server.URL, "", nil, realClock{}, rand.Reader, 0), work: work}
	var emitted int
	send := func(ctx context.Context, name string, packet []byte) wire.WakeReason {
		emitted++
		if name != "test-vlan-A" || ctx.Err() != nil {
			t.Fatalf("unexpected local interface or expired send: %q, %v", name, ctx.Err())
		}
		links := map[string][]net.Addr{
			"test-vlan-A": {&net.IPNet{IP: net.IPv4(192, 168, 1, 14), Mask: net.CIDRMask(24, 32)}},
			"test-vlan-B": {&net.IPNet{IP: net.IPv4(192, 168, 1, 14), Mask: net.CIDRMask(24, 32)}},
		}
		source, broadcast := wakeIPv4(links[name])
		if source.String() != "192.168.1.14" || broadcast.String() != "192.168.1.255" {
			t.Fatalf("local broadcast = %v -> %v", source, broadcast)
		}
		if combined, _ := wakeIPv4(append(links["test-vlan-A"], links["test-vlan-B"]...)); combined != nil {
			t.Fatal("ambiguous interface addresses allowed broadcast")
		}
		want := append(bytes.Repeat([]byte{0xff}, 6), bytes.Repeat([]byte{2, 0x11, 0x22, 0x33, 0x44, 0x55}, 16)...)
		if !bytes.Equal(packet, want) {
			t.Fatalf("frame does not match the enrolled MAC")
		}
		return ""
	}
	got, err := k.relayWake(t.Context(), credential, 1, site, "test-vlan-A", send)
	if err != nil || got.Job == nil || got.Job.State != wire.WakeSent {
		t.Fatalf("relay result = %+v, %v", got, err)
	}
	got, err = k.relayWake(t.Context(), credential, 1, site, "test-vlan-A", send)
	if err != nil || got.Job != nil || emitted != 1 || receipts.Load() != 1 {
		t.Fatalf("relay retried dispatch: %+v, %v; writes %d, receipts %d", got, err, emitted, receipts.Load())
	}
	got, err = k.relayWake(t.Context(), credential, 1, site, "test-vlan-A", send)
	if !errors.Is(err, context.DeadlineExceeded) || got.Job == nil || got.Job.State != wire.WakeClaimed ||
		emitted != 1 || receipts.Load() != 1 {
		t.Fatalf("expired grant changed dispatch evidence: %+v, %v; writes %d, receipts %d", got, err, emitted, receipts.Load())
	}
	replacement := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("wake receipt crossed into a different configured server")
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer replacement.Close()
	_, err = k.relayWake(t.Context(), credential, 1, site, "test-vlan-A",
		func(_ context.Context, _ string, _ []byte) wire.WakeReason {
			cancelWork()
			k.work = t.Context()
			k.client = newAPIClient(replacement.URL, "", nil, realClock{}, rand.Reader, 0)
			return ""
		})
	if !errors.Is(err, context.Canceled) || receipts.Load() != 1 {
		t.Fatalf("reconfiguration failed to cancel the old relay flow: %v, receipts %d", err, receipts.Load())
	}
	if result := nativeWake(t.Context(), "", nil); result != wire.WakeNoInterface {
		t.Fatalf("missing local interface = %q", result)
	}
}
