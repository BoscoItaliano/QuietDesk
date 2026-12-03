package server

import (
	"net/http"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/retention"
	"quietdesk/server/internal/testclient"
)

func TestWakeRelayUsesSiteAndFreshTargetProof(t *testing.T) {
	f := newFixture(t, false)
	home := f.create("wake-owner")
	other := f.create("wake-outsider")
	owner, outsider := f.device(), f.device()
	f.logIn(owner, home.Username)
	f.logIn(outsider, other.Username)
	manage := func(req wire.ManagedMachineOwnerRequest) wire.ManagedMachineStatus {
		t.Helper()
		return signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, wire.ManagedMachineOwnerPath, req, http.StatusOK)
	}
	enroll := func() *testclient.Client {
		t.Helper()
		personal, machine := f.device(), f.device()
		f.logIn(personal, home.Username)
		reserved := manage(wire.ManagedMachineOwnerRequest{Action: wire.MachineReserve, ID: machine.Device.UUID,
			DeviceUUID: personal.Device.UUID, SignPub: machine.Device.SignPub})
		signed[wire.ManagedMachineStatus](t, machine, http.MethodPost, wire.ManagedMachineRuntimePath,
			wire.ManagedMachineRuntimeRequest{Version: reserved.Version}, http.StatusOK)
		manage(wire.ManagedMachineOwnerRequest{Action: wire.MachineConfirm, ID: reserved.ID, Version: reserved.Version})
		return machine
	}
	target, relayA, relayB, targetB := enroll(), enroll(), enroll(), enroll()
	siteA, siteB, key := f.device().Device.UUID, f.device().Device.UUID, f.device().Device.UUID
	ownerCall := func(req wire.WakeOwnerRequest) wire.WakeOwnerReply {
		t.Helper()
		return signed[wire.WakeOwnerReply](t, owner, http.MethodPost, wire.WakeOwnerPath, req, http.StatusOK)
	}
	inspect := func(id string, want wire.WakeState) *wire.WakeJob {
		t.Helper()
		job := ownerCall(wire.WakeOwnerRequest{Action: wire.WakeInspect, ID: id}).Job
		if job == nil || job.State != want {
			t.Fatalf("want %s, got %+v", want, job)
		}
		return job
	}
	agent := func(client *testclient.Client, site, id string, reason wire.WakeReason) wire.WakeRuntimeReply {
		t.Helper()
		return signed[wire.WakeRuntimeReply](t, client, http.MethodPost, wire.WakeRuntimePath,
			wire.WakeRuntimeRequest{Version: 1, Site: site, ID: id, Reason: reason}, http.StatusOK)
	}
	heartbeat := func(client *testclient.Client, proof string) wire.ManagedMachineStatus {
		t.Helper()
		return signed[wire.ManagedMachineStatus](t, client, http.MethodPost, wire.ManagedMachineRuntimePath,
			wire.ManagedMachineRuntimeRequest{Version: 1, Role: wire.MachineAgent, WakeProof: proof}, http.StatusOK)
	}
	create := wire.WakeOwnerRequest{Action: wire.WakeCreate, Machine: target.Device.UUID, Key: key}
	if got := ownerCall(create); got.Reason != wire.WakeNotRegistered {
		t.Fatalf("unregistered = %+v", got)
	}
	ownerCall(wire.WakeOwnerRequest{Action: wire.WakeConfigureSite, Machine: target.Device.UUID, Site: siteA})
	ownerCall(wire.WakeOwnerRequest{Action: wire.WakeConfigureSite, Machine: relayA.Device.UUID, Site: siteA})
	ownerCall(wire.WakeOwnerRequest{Action: wire.WakeConfigureSite, Machine: relayB.Device.UUID, Site: siteB})
	ownerCall(wire.WakeOwnerRequest{Action: wire.WakeConfigureSite, Machine: targetB.Device.UUID, Site: siteB})
	if got := ownerCall(create); got.Reason != wire.WakeNoProxy {
		t.Fatalf("missing proxy = %+v", got)
	}
	register := wire.WakeOwnerRequest{Action: wire.WakeRegister, Machine: target.Device.UUID, Site: siteA,
		Proxy: relayB.Device.UUID, MAC: "02-11-22-33-44-55"}
	if got := ownerCall(register); got.Reason != wire.WakeSiteMismatch {
		t.Fatalf("cross-site enrollment = %+v", got)
	}
	register.Proxy = relayA.Device.UUID
	testRegistration := register
	testRegistration.TestDevice = f.device().Device.UUID
	fail(t, owner, http.MethodPost, wire.WakeOwnerPath, testRegistration, wire.CodeNotAllowed)
	fail(t, relayA, http.MethodPost, wire.WakeRuntimePath,
		wire.WakeRuntimeRequest{Version: 1, Site: siteA, TestDevice: testRegistration.TestDevice}, wire.CodeNotAllowed)
	injected := register
	injected.MAC = "ff:ff:ff:ff:ff:ff"
	fail(t, owner, http.MethodPost, wire.WakeOwnerPath, injected, wire.CodeBadRequest)
	if got := ownerCall(register); got.Reason != "" {
		t.Fatalf("registration = %+v", got)
	}
	if before := heartbeat(target, ""); before.WakeChallenge != "" {
		t.Fatal("historical heartbeat already bears a proof")
	}

	alias := create
	alias.Key = f.device().Device.UUID
	concurrent := func(client *testclient.Client, path string, inputs []any) []*http.Response {
		t.Helper()
		type result struct {
			response *http.Response
			err      error
		}
		start := make(chan struct{})
		results := make(chan result, len(inputs))
		for _, input := range inputs {
			go func() {
				<-start
				response, err := client.Do(t.Context(), http.MethodPost, wire.APIPrefix+path, input)
				results <- result{response, err}
			}()
		}
		close(start)
		var responses []*http.Response
		for range inputs {
			r := <-results
			if r.err != nil {
				t.Fatal(r.err)
			}
			responses = append(responses, r.response)
		}
		return responses
	}
	var id string
	for _, response := range concurrent(owner, wire.WakeOwnerPath, []any{create, alias, create, alias}) {
		job := decodeResponse[wire.WakeOwnerReply](t, response, http.StatusOK).Job
		if job == nil || job.State != wire.WakePending || job.RequestedBy != owner.Device.UUID || id != "" && id != job.ID {
			t.Fatalf("submission did not coalesce: %+v", job)
		}
		id = job.ID
	}
	fail(t, outsider, http.MethodPost, wire.WakeOwnerPath, create, wire.CodeNotFound)
	fail(t, outsider, http.MethodPost, wire.WakeOwnerPath, wire.WakeOwnerRequest{Action: wire.WakeInspect, ID: id}, wire.CodeNotFound)
	// Both relays arrive over loopback. Giving B A's site ID also cannot claim A's task.
	if got := agent(relayB, siteA, "", ""); got.Job != nil || got.MAC != "" {
		t.Fatalf("foreign relay learned job: %+v", got)
	}
	registerB := wire.WakeOwnerRequest{Action: wire.WakeRegister, Machine: targetB.Device.UUID, Site: siteB,
		Proxy: relayB.Device.UUID, MAC: "02:00:00:00:00:22"}
	if got := ownerCall(registerB); got.Reason != "" {
		t.Fatalf("site B registration = %+v", got)
	}
	foreignKey := create
	foreignKey.Machine = targetB.Device.UUID
	fail(t, owner, http.MethodPost, wire.WakeOwnerPath, foreignKey, wire.CodeDeviceConflict)
	createB := foreignKey
	createB.Key = f.device().Device.UUID
	idB := ownerCall(createB).Job.ID
	grantB := agent(relayB, siteB, "", "")
	if grantB.Job == nil || grantB.Job.ID != idB || grantB.MAC != registerB.MAC {
		t.Fatalf("site B did not receive only its own target: %+v", grantB)
	}
	agent(relayB, siteB, idB, wire.WakeNoInterface)
	poll := wire.WakeRuntimeRequest{Version: 1, Site: siteA}
	grants := 0
	for _, response := range concurrent(relayA, wire.WakeRuntimePath, []any{poll, poll, poll}) {
		grant := decodeResponse[wire.WakeRuntimeReply](t, response, http.StatusOK)
		if grant.Job == nil {
			continue
		}
		grants++
		if grant.Job.ID != id || grant.MAC != "02:11:22:33:44:55" || grant.BudgetMillis != wire.WakeGrantMillis {
			t.Fatalf("bad grant: %+v", grant)
		}
	}
	if grants != 1 {
		t.Fatalf("received %d dispatch grants", grants)
	}
	if got := heartbeat(target, ""); got.WakeChallenge != "" {
		t.Fatal("target heartbeat before send offered a proof")
	}
	f.now.Add(1)
	sent := agent(relayA, siteA, id, "").Job
	if sent.State != wire.WakeSent || sent.SentAt == 0 || sent.OnlineAt != 0 {
		t.Fatalf("incorrect send receipt: %+v", sent)
	}
	if retry := agent(relayA, siteA, id, wire.WakeSendFailed).Job; *retry != *sent {
		t.Fatalf("retry changed terminal send evidence: %+v", retry)
	}
	if proof := heartbeat(target, "").WakeChallenge; proof == "" || proof == id {
		t.Fatalf("expected independent challenge")
	} else {
		heartbeat(relayA, proof)
		inspect(id, wire.WakeSent)
		heartbeat(target, proof)
	}
	if job := inspect(id, wire.WakeOnline); job.OnlineAt < sent.SentAt {
		t.Fatalf("online timestamp precedes send: %+v", job)
	}
	if retry := ownerCall(alias); retry.Job.ID != id || retry.Job.State != wire.WakeOnline {
		t.Fatalf("alias forgot the original job: %+v", retry)
	}

	newJob := func() string {
		t.Helper()
		f.now.Add(11)
		request := create
		request.Key = f.device().Device.UUID
		return ownerCall(request).Job.ID
	}
	failed := newJob()
	if job := agent(relayA, siteB, "", "").Job; job == nil || job.ID != failed || job.Reason != wire.WakeSiteMismatch {
		t.Fatalf("wrong local network = %+v", job)
	}
	missingInterface := newJob()
	agent(relayA, siteA, "", "")
	if job := agent(relayA, siteA, missingInterface, wire.WakeNoInterface).Job; job.State != wire.WakeFailed || job.Reason != wire.WakeNoInterface {
		t.Fatalf("missing network interface = %+v", job)
	}

	timedOut := newJob()
	agent(relayA, siteA, "", "")
	f.now.Add(120)
	if job := agent(relayA, siteA, timedOut, "").Job; job.State != wire.WakeTimedOut || job.Reason != wire.WakeDispatchUnknown {
		t.Fatalf("late receipt changed uncertain dispatch: %+v", job)
	}
	expired := newJob()
	f.now.Add(120)
	if got := agent(relayA, siteA, "", ""); got.Job != nil {
		t.Fatalf("relay received expired work: %+v", got)
	}
	inspect(expired, wire.WakeTimedOut)
	noProof := newJob()
	agent(relayA, siteA, "", "")
	agent(relayA, siteA, noProof, "")
	f.now.Add(120)
	if job := inspect(noProof, wire.WakeTimedOut); job.SentAt == 0 || job.OnlineAt != 0 {
		t.Fatalf("timeout lost send evidence or inferred online: %+v", job)
	}
	canceled := newJob()
	ownerCall(wire.WakeOwnerRequest{Action: wire.WakeCancel, ID: canceled})
	if got := agent(relayA, siteA, "", ""); got.Job != nil {
		t.Fatalf("canceled job dispatched: %+v", got)
	}
	revoked := newJob()
	agent(relayA, siteA, "", "")
	ownerCall(wire.WakeOwnerRequest{Action: wire.WakeConfigureSite, Machine: relayA.Device.UUID, Site: siteB})
	if job := agent(relayA, siteA, revoked, "").Job; job.State != wire.WakeRevoked || job.Reason != wire.WakeAuthorizationRevoked || job.SentAt != 0 {
		t.Fatalf("late receipt modified revoked job: %+v", job)
	}
	if members := ownerCall(wire.WakeOwnerRequest{Action: wire.WakeList}).Members; len(members) != 4 {
		t.Fatalf("site move lost unrelated membership: %+v", members)
	}
	ownerCall(wire.WakeOwnerRequest{Action: wire.WakeConfigureSite, Machine: relayA.Device.UUID, Site: siteA})
	ownerCall(register)
	f.now.Add(61)
	rateLimited := newJob()
	for range 11 {
		alias := create
		alias.Key = f.device().Device.UUID
		if job := ownerCall(alias).Job; job.ID != rateLimited {
			t.Fatalf("quota aliases did not refer to the active task: %+v", job)
		}
	}
	excess := create
	excess.Key = f.device().Device.UUID
	fail(t, owner, http.MethodPost, wire.WakeOwnerPath, excess, wire.CodeRateLimited)

	agent(relayA, siteA, "", "")
	manage(wire.ManagedMachineOwnerRequest{Action: wire.MachineRevoke, ID: relayA.Device.UUID, Version: 1})
	fail(t, relayA, http.MethodPost, wire.WakeRuntimePath,
		wire.WakeRuntimeRequest{Version: 1, Site: siteA, ID: rateLimited}, wire.CodeDeviceRevoked)
	if job := inspect(rateLimited, wire.WakeRevoked); job.Reason != wire.WakeAuthorizationRevoked {
		t.Fatalf("machine retirement did not revoke the job: %+v", job)
	}
	f.now.Add(86400 + 120)
	if err := retention.Sweep(t.Context(), f.db, f.clock()); err != nil {
		t.Fatal(err)
	}
	assertScalar(t, f, "SELECT count(*) FROM wake_jobs", 0)
	assertScalar(t, f, "SELECT count(*) FROM wake_keys", 0)
}
