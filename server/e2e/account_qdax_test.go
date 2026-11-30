package e2e

import (
	"bytes"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
)

func TestSignedServerDirectoryGatesAccountExchanges(t *testing.T) {
	f := runServer(t)
	for _, name := range []string{"qdax-fixture", "other-fixture"} {
		if _, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: name, Password: password}); err != nil {
			t.Fatal(err)
		}
	}
	login := func(name, account string) installation {
		t.Helper()
		k := openKernel(t, f.url, name)
		if err := k.LoginPassword(kernel.PasswordLogin{Username: account, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, k.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn && len(s.Devices) > 0 })
		return k
	}
	host := login("Fixture host", "qdax-fixture")
	if err := host.SetHost(kernel.HostStatus{Sharing: true, Port: 5908, LAN: []string{"192.168.20.12"}}); err != nil {
		t.Fatal(err)
	}
	hostID := host.Snapshot().Device.UUID
	viewer := login("Fixture viewer", "qdax-fixture")
	viewerID := viewer.Snapshot().Device.UUID
	waitSnapshot(t, viewer.Kernel, func(s kernel.Snapshot) bool { return peerPresent(s.Devices, hostID, "", "connectable") })
	vs, hs, h1 := startKernelExchange(t, viewer.Kernel, host.Kernel)
	v2, err := viewer.ViewerStep(t.Context(), vs.Session, h1)
	if err != nil {
		t.Fatal(err)
	}
	next, err := host.HostStep(t.Context(), hs.Session, v2.Send)
	if err != nil || next.Decision == nil || next.Decision.Scope != wire.ScopeFull || next.Decision.Action != "approve" {
		t.Fatalf("real server account handshake decision: %v", err)
	}
	const id = "e4b1aff3-d3ba-4627-91f6-db63e62d04e6"
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	defer clear(key)
	credential := kernel.ExchangeCredential{ID: id, Key: key, Scope: next.Decision.Scope, ExpiresAt: next.Decision.ExpiresAt}
	h2, err := host.HostFinish(hs.Session, true, &credential)
	if err != nil {
		t.Fatal(err)
	}
	result, err := viewer.ViewerStep(t.Context(), vs.Session, h2.Send)
	if err != nil || result.Result == nil || !result.Result.OK || result.Result.Credential == nil ||
		result.Result.Credential.Scope != wire.ScopeFull || !bytes.Equal(result.Result.Credential.Key, key) {
		t.Fatalf("real server account grant: %v", err)
	}

	outsider := login("Outside account fixture", "other-fixture")
	vs, _, h1 = startKernelExchange(t, outsider.Kernel, host.Kernel)
	if rejected, err := outsider.ViewerStep(t.Context(), vs.Session, h1); kernel.PublicError(err).Code != "handshake" || len(rejected.Send) != 0 {
		t.Fatal("different account viewer sent its proof")
	}
	bad, complete := rawKernelViewer(t, host.Kernel, readTestIdentity(t, outsider.opts))
	requireRejected(t, bad, complete, wire.ExchangeNotAllowed)

	disabled := false
	if _, err := host.SetSettings(kernel.SettingsPatch{AccountDirect: &disabled}); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, viewer.Kernel, func(s kernel.Snapshot) bool { return peerPresent(s.Devices, hostID, "", "notSharing") })
	bad, complete = rawKernelViewer(t, host.Kernel, readTestIdentity(t, viewer.opts))
	requireRejected(t, bad, complete, wire.ExchangeNotAllowed)

	enabled := true
	if _, err := host.SetSettings(kernel.SettingsPatch{AccountDirect: &enabled}); err != nil {
		t.Fatal(err)
	}
	stored := readTestIdentity(t, viewer.opts)
	if err := host.RemoveDevice(t.Context(), viewerID); err != nil {
		t.Fatal(err)
	}
	waitSnapshot(t, viewer.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedOut })
	bad, complete = rawKernelViewer(t, host.Kernel, stored)
	requireRejected(t, bad, complete, wire.ExchangeNotAllowed)
}

func startKernelExchange(t *testing.T, viewer, host *kernel.Kernel) (kernel.ExchangeStart, kernel.ExchangeStart, []byte) {
	t.Helper()
	vs, err := viewer.ViewerStart("account", host.Snapshot().Device.UUID)
	if err != nil {
		t.Fatal(err)
	}
	hs, err := host.HostStart()
	if err != nil {
		t.Fatal(err)
	}
	h1, err := host.HostStep(t.Context(), hs.Session, vs.Send)
	if err != nil {
		t.Fatal(err)
	}
	return vs, hs, h1.Send
}

type rawExchange struct {
	key [32]byte
	th2 wire.Transcript
}

func rawKernelViewer(t *testing.T, host *kernel.Kernel, id testIdentity) (kernel.ExchangeStep, rawExchange) {
	t.Helper()
	defer clear(id.Identity.Seed)
	e, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	v1, err := (wire.ViewerHello{Mode: wire.ExchangeAccount, Target: host.Snapshot().Device.UUID, Ephemeral: [32]byte(e.PublicKey().Bytes())}).MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	hs, err := host.HostStart()
	if err != nil {
		t.Fatal(err)
	}
	h1, err := host.HostStep(t.Context(), hs.Session, v1)
	if err != nil {
		t.Fatal(err)
	}
	reply, core, err := wire.ParseHostHello(h1.Send)
	if err != nil {
		t.Fatal(err)
	}
	th1, err := wire.Transcript1(v1, core)
	if err != nil {
		t.Fatal(err)
	}
	keys, err := wire.DeriveExchangeKeys(e, reply.Ephemeral, th1)
	if err != nil {
		t.Fatal(err)
	}
	private := ed25519.NewKeyFromSeed(id.Identity.Seed)
	defer clear(private)
	signature, err := wire.SignViewerProof(private, th1)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := wire.SealV2(keys.Viewer, th1, wire.ViewerProof{Certificate: id.Certificate, Signature: signature})
	if err != nil {
		t.Fatal(err)
	}
	th2, err := wire.Transcript2(th1, v2)
	if err != nil {
		t.Fatal(err)
	}
	outcome, err := host.HostStep(t.Context(), hs.Session, v2)
	if err != nil {
		t.Fatal(err)
	}
	return outcome, rawExchange{key: keys.Host, th2: th2}
}

func requireRejected(t *testing.T, step kernel.ExchangeStep, raw rawExchange, reason wire.ExchangeReason) {
	t.Helper()
	result, err := wire.OpenH2(raw.key, raw.th2, step.Send)
	if err != nil || !step.Done || result.OK || result.Reason != reason {
		t.Fatalf("expected encrypted %q, got %q (%v)", reason, result.Reason, err)
	}
}
