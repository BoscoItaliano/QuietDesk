package server

import (
	"net/http"
	"testing"
	"time"

	"quietdesk/account/wire"
	"quietdesk/server/internal/testclient"
)

func TestWakeTestDeviceReceipts(t *testing.T) {
	f := newFixtureWithOptions(t, false, func(_ *fixture, options *Options) {
		options.Features.WakeTestDevices = true
	})
	account := f.create("simulated-wake-owner")
	owner := f.device()
	f.logIn(owner, account.Username)
	enroll := func() *testclient.Client {
		t.Helper()
		personal, machine := f.device(), f.device()
		f.logIn(personal, account.Username)
		reserved := signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, wire.ManagedMachineOwnerPath,
			wire.ManagedMachineOwnerRequest{Action: wire.MachineReserve, ID: machine.Device.UUID,
				DeviceUUID: personal.Device.UUID, SignPub: machine.Device.SignPub}, http.StatusOK)
		signed[wire.ManagedMachineStatus](t, machine, http.MethodPost, wire.ManagedMachineRuntimePath,
			wire.ManagedMachineRuntimeRequest{Version: reserved.Version}, http.StatusOK)
		signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, wire.ManagedMachineOwnerPath,
			wire.ManagedMachineOwnerRequest{Action: wire.MachineConfirm, ID: reserved.ID, Version: reserved.Version}, http.StatusOK)
		return machine
	}
	target, relay := enroll(), enroll()
	site, otherSite, device := f.device().Device.UUID, f.device().Device.UUID, f.device().Device.UUID
	ownerCall := func(req wire.WakeOwnerRequest) wire.WakeOwnerReply {
		t.Helper()
		return signed[wire.WakeOwnerReply](t, owner, http.MethodPost, wire.WakeOwnerPath, req, http.StatusOK)
	}
	runtime := func(client *testclient.Client, req wire.WakeRuntimeRequest) wire.WakeRuntimeReply {
		t.Helper()
		return signed[wire.WakeRuntimeReply](t, client, http.MethodPost, wire.WakeRuntimePath, req, http.StatusOK)
	}
	heartbeat := func(client *testclient.Client, proof string) string {
		t.Helper()
		return signed[wire.ManagedMachineStatus](t, client, http.MethodPost, wire.ManagedMachineRuntimePath,
			wire.ManagedMachineRuntimeRequest{Version: 1, Role: wire.MachineAgent, WakeProof: proof}, http.StatusOK).WakeChallenge
	}
	inspect := func(id string) *wire.WakeJob {
		t.Helper()
		return ownerCall(wire.WakeOwnerRequest{Action: wire.WakeInspect, ID: id}).Job
	}
	for _, machine := range []*testclient.Client{target, relay} {
		ownerCall(wire.WakeOwnerRequest{Action: wire.WakeConfigureSite, Machine: machine.Device.UUID, Site: site})
	}
	register := wire.WakeOwnerRequest{Action: wire.WakeRegister, Machine: target.Device.UUID, Site: site,
		Proxy: relay.Device.UUID, MAC: "02:00:00:00:00:91", TestDevice: device}
	if got := ownerCall(register); got.Reason != "" {
		t.Fatalf("registration = %+v", got)
	}
	var enrolledDevice string
	for _, member := range ownerCall(wire.WakeOwnerRequest{Action: wire.WakeList}).Members {
		if member.Machine == target.Device.UUID {
			enrolledDevice = member.TestDevice
		}
	}
	if enrolledDevice != device {
		t.Fatal("test device missing from owner's site list")
	}

	create := wire.WakeOwnerRequest{Action: wire.WakeCreate, Machine: target.Device.UUID, Key: f.device().Device.UUID}
	if got := ownerCall(create); got.Job != nil || got.Reason != wire.WakeTestConfirmation {
		t.Fatalf("unconfirmed operation = %+v", got)
	}
	create.TestDevice = device
	job := ownerCall(create).Job
	if job == nil || ownerCall(create).Job.ID != job.ID {
		t.Fatal("confirmation did not preserve the original operation on retry")
	}
	legacy := wire.WakeRuntimeRequest{Version: 1, Site: site}
	poll := wire.WakeRuntimeRequest{Version: 1, Site: site, TestDevice: device}
	wrongSite := poll
	wrongSite.Site = otherSite
	for _, got := range []wire.WakeRuntimeReply{runtime(relay, legacy), runtime(relay, wrongSite), runtime(target, poll)} {
		if got.Job != nil || got.MAC != "" {
			t.Fatalf("unbound poll obtained a grant: %+v", got)
		}
	}
	if proof := heartbeat(target, ""); proof != "" {
		t.Fatal("historical target heartbeat obtained a challenge")
	}

	provider := simulatedWakeProvider{target: target.Device.UUID, relay: relay.Device.UUID,
		site: site, device: device, mac: register.MAC, power: wire.WakeTestPowerOff, connected: true}
	dispatch := func() wire.WakeRuntimeRequest {
		t.Helper()
		start := time.Now()
		grant := runtime(relay, poll)
		receipt := provider.dispatch(t, grant, start)
		req := poll
		req.ID, req.TestReceipt = grant.Job.ID, &receipt
		return req
	}
	receipt := dispatch()
	if got := runtime(relay, poll); got.Job != nil {
		t.Fatal("a repeated poll issued a second dispatch grant")
	}
	legacy.ID = receipt.ID
	fail(t, relay, http.MethodPost, wire.WakeRuntimePath, legacy, wire.CodeNotFound)
	got := runtime(relay, receipt).Job
	want := wire.WakeTestReceipt{Provider: wire.WakeTestProviderConfirmed, Power: wire.WakeTestPowerOn}
	if got.TestReceipt == nil || *got.TestReceipt != want || got.SentAt != 0 || got.OnlineAt != 0 {
		t.Fatalf("provider confirmation substituted forwarding or presence: %+v", got)
	}
	lostReplyRetry := receipt
	lostReplyRetry.TestReceipt = &wire.WakeTestReceipt{Provider: wire.WakeTestProviderRejected, Power: wire.WakeTestPowerOff}
	if got := runtime(relay, lostReplyRetry).Job; got.TestReceipt == nil || *got.TestReceipt != want {
		t.Fatalf("duplicate receipt replaced evidence: %+v", got)
	}
	proof := heartbeat(target, "")
	if proof == "" {
		t.Fatal("target did not receive an independent challenge")
	}
	heartbeat(relay, proof)
	if got := inspect(job.ID); got.OnlineAt != 0 {
		t.Fatal("relay spoofed the target heartbeat")
	}
	heartbeat(target, proof)
	if got := inspect(job.ID); got.State != wire.WakeOnline || got.OnlineAt == 0 || got.SentAt != 0 || *got.TestReceipt != want {
		t.Fatalf("target proof did not preserve separate evidence: %+v", got)
	}

	next := func() string {
		t.Helper()
		f.now.Add(11)
		create.Key = f.device().Device.UUID
		return ownerCall(create).Job.ID
	}
	// A wake box can report forwarding while its outlet still reads off.
	provider.power, provider.forwardMode = wire.WakeTestPowerOff, true
	id := next()
	got = runtime(relay, dispatch()).Job
	if got.ID != id || got.State != wire.WakeSent || got.SentAt == 0 || got.OnlineAt != 0 ||
		*got.TestReceipt != (wire.WakeTestReceipt{Provider: wire.WakeTestProviderUnknown, Forwarded: true, Power: wire.WakeTestPowerOff}) {
		t.Fatalf("forwarded receipt = %+v", got)
	}
	f.now.Add(120)
	if got := inspect(id); got.State != wire.WakeTimedOut || got.SentAt == 0 || got.TestReceipt.Power != wire.WakeTestPowerOff {
		t.Fatalf("timeout lost forwarding or outlet evidence: %+v", got)
	}

	provider.connected = false
	id = next()
	runtime(relay, dispatch())
	f.now.Add(120)
	if got := inspect(id); got.State != wire.WakeTimedOut || got.Reason != wire.WakeDispatchUnknown || got.OnlineAt != 0 ||
		*got.TestReceipt != (wire.WakeTestReceipt{Provider: wire.WakeTestProviderUnknown, Power: wire.WakeTestPowerUnknown}) {
		t.Fatalf("disconnected provider = %+v", got)
	}

	id = next()
	late := dispatch()
	remove := wire.WakeOwnerRequest{Action: wire.WakeUnregister, Machine: target.Device.UUID}
	ownerCall(remove)
	if got := runtime(relay, late).Job; got.ID != id || got.State != wire.WakeRevoked || got.TestReceipt != nil {
		t.Fatalf("late receipt changed revoked work: %+v", got)
	}
	if got := runtime(relay, poll); got.Job != nil || provider.dispatches != 2 {
		t.Fatalf("adapter performed unexpected writes: %d", provider.dispatches)
	}
}

type simulatedWakeProvider struct {
	target, relay, site, device, mac string
	power                            wire.WakeTestPower
	connected, forwardMode           bool
	dispatches                       int
}

// The test adapter owns one in-memory outlet. Its only service calls are signed
// loopback calls in the test. The adapter uses no LAN or hardware transports.
func (s *simulatedWakeProvider) dispatch(t *testing.T, grant wire.WakeRuntimeReply, start time.Time) wire.WakeTestReceipt {
	t.Helper()
	j := grant.Job
	if j == nil || j.State != wire.WakeClaimed || j.Target != s.target || j.Proxy != s.relay ||
		j.ProxyVersion != 1 || j.Site != s.site || j.TestDevice != s.device || grant.MAC != s.mac ||
		grant.BudgetMillis > wire.WakeGrantMillis || time.Since(start) >= time.Duration(grant.BudgetMillis)*time.Millisecond {
		t.Fatalf("adapter received an invalid grant: %+v", grant)
	}
	if !s.connected {
		return wire.WakeTestReceipt{Provider: wire.WakeTestProviderUnknown, Power: wire.WakeTestPowerUnknown}
	}
	s.dispatches++
	if s.forwardMode {
		return wire.WakeTestReceipt{Provider: wire.WakeTestProviderUnknown, Forwarded: true, Power: s.power}
	}
	s.power = wire.WakeTestPowerOn
	return wire.WakeTestReceipt{Provider: wire.WakeTestProviderConfirmed, Power: s.power}
}
