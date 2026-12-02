package e2e

import (
	"crypto/rand"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
)

func TestOrganizationPolicy(t *testing.T) {
	f := runServer(t)
	ctx := t.Context()
	login := func(name string) auth.Actor {
		t.Helper()
		orgPasswordAccount(t, f, name)
		k := openKernel(t, f.url, name, wire.OrganizationHostCapability)
		if err := k.LoginPassword(kernel.PasswordLogin{Username: name, Password: password}); err != nil {
			t.Fatal(err)
		}
		s := waitSnapshot(t, k.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
		return auth.Actor{AccountID: s.Account.ID, DeviceUUID: s.Device.UUID}
	}
	host, viewer, outsider := login("policy-host"), login("policy-viewer"), login("policy-outsider")
	req := orgGrantSetup(t, f, host, viewer)
	s := f.service.Organizations
	mutation := func(req wire.OrganizationWriteRequest) string {
		t.Helper()
		req.MutationID, _ = auth.NewUUID()
		out, err := s.Write(ctx, host, req)
		if err != nil {
			t.Fatal(err)
		}
		return out.ID
	}
	group := mutation(wire.OrganizationWriteRequest{OrganizationID: req.OrganizationID, Action: "create-group", Name: "Lab"})
	mutation(wire.OrganizationWriteRequest{OrganizationID: req.OrganizationID, Action: "move-machine", GroupID: group, TargetID: req.MachineID})

	// Claim a legacy lease first. Its next check must fail after a mandatory policy is written.
	legacy, err := s.IssueGrant(ctx, viewer, req)
	if err != nil {
		t.Fatal(err)
	}
	claim := wire.OrganizationGrantCheck{Action: req.Action, Token: legacy.Token, SubjectAccount: viewer.AccountID, SubjectDevice: viewer.DeviceUUID}
	if _, err := s.CheckGrant(ctx, host, claim); err != nil {
		t.Fatal(err)
	}
	write := func(scope, target string, previous int64, profile *wire.OrganizationPermissionProfile, restore int64) {
		t.Helper()
		out, err := s.WritePolicy(ctx, host, wire.OrganizationPolicyWrite{OrganizationID: req.OrganizationID, Scope: scope,
			TargetID: target, IfRevision: previous, Profile: profile, RestoreVersion: restore})
		if err != nil || out.Revision != previous+1 {
			t.Fatalf("write revision %d: %+v %v", previous, out, err)
		}
	}
	write("organization", req.OrganizationID, 0, &wire.OrganizationPermissionProfile{DenyControl: true}, 0)
	write("group", group, 1, &wire.OrganizationPermissionProfile{RequireWatermark: true}, 0)
	write("device", req.MachineID, 2, &wire.OrganizationPermissionProfile{}, 0)
	read := wire.OrganizationPolicyRead{OrganizationID: req.OrganizationID, MachineID: req.MachineID}
	policy, err := s.ReadPolicy(ctx, viewer, read)
	if err != nil || policy.Revision != 3 || !policy.Effective.DenyControl || !policy.Effective.RequireWatermark ||
		len(policy.Effective.Sources) != 3 || policy.Effective.Sources[1].TargetID != group ||
		policy.Effective.Sources[2].Version != 3 {
		t.Fatalf("effective version and sources: %+v %v", policy, err)
	}
	if _, err := s.ReadPolicy(ctx, outsider, read); err == nil {
		t.Fatal("outsider read organization policy")
	}
	stale := wire.OrganizationPolicyWrite{OrganizationID: req.OrganizationID, Scope: "device", TargetID: req.MachineID,
		IfRevision: 2, Profile: &wire.OrganizationPermissionProfile{}}
	if _, err := s.WritePolicy(ctx, host, stale); err == nil {
		t.Fatal("stale write succeeded")
	}
	if _, err := s.CheckGrant(ctx, host, wire.OrganizationGrantCheck{ID: legacy.ID, Action: req.Action}); err == nil {
		t.Fatal("legacy host retained a lease requiring policy enforcement")
	}
	if _, err := s.IssueGrant(ctx, viewer, req); err == nil {
		t.Fatal("grant issued to host without policy processor")
	}
	write("group", group, 3, &wire.OrganizationPermissionProfile{}, 0)
	write("group", group, 4, nil, 2)
	restored, err := s.ReadPolicy(ctx, host, read)
	if err != nil || !restored.Effective.RequireWatermark || restored.Effective.Sources[1].Version != 5 {
		t.Fatalf("rollback did not append the historical profile: %+v %v", restored, err)
	}
	stale.IfRevision = 5
	results := make(chan error, 2)
	for range 2 {
		go func() {
			_, err := s.WritePolicy(ctx, host, stale)
			results <- err
		}()
	}
	var saved, conflicts int
	for range 2 {
		err := <-results
		var failure auth.Failure
		switch {
		case err == nil:
			saved++
		case errors.As(err, &failure) && failure.Response.Error.Code == wire.CodeOrganizationConflict:
			conflicts++
		default:
			t.Fatalf("unexpected concurrent write outcome: %v", err)
		}
	}
	if saved != 1 || conflicts != 1 {
		t.Fatalf("concurrent compare-and-set: %d saved, %d conflicts", saved, conflicts)
	}
	var policyEvents, sensitive int
	if err := f.db.QueryRow(`SELECT
		SUM(action='organization.policy.write'),
		SUM(CASE WHEN CAST(detail_json AS TEXT) LIKE '%token%' OR CAST(detail_json AS TEXT) LIKE '%watermark%'
			OR CAST(detail_json AS TEXT) LIKE '%denyControl%' THEN 1 ELSE 0 END)
		FROM audit WHERE action LIKE 'organization.policy.%' OR action LIKE 'organization.grant.%'`).
		Scan(&policyEvents, &sensitive); err != nil || policyEvents != 6 || sensitive != 0 {
		t.Fatalf("policy and grant audit: %d policy mutations, %d sensitive details, %v", policyEvents, sensitive, err)
	}
}

type policyClock struct {
	quickPoll
	seconds atomic.Int64
}

func (c *policyClock) Now() time.Time {
	return time.Now().Add(time.Duration(c.seconds.Load()) * time.Second)
}

func TestOrganizationPolicyKernel(t *testing.T) {
	var offline atomic.Bool
	f := runAccountFixture(t, nil, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if offline.Load() && r.URL.Path == wire.APIPrefix+wire.OrganizationGrantCheckPath {
				http.Error(w, "synthetic outage", http.StatusBadGateway)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	ctx := t.Context()
	login := func(name string, caps ...string) (installation, auth.Actor) {
		t.Helper()
		orgPasswordAccount(t, f, name)
		k := openKernel(t, f.url, name, caps...)
		if err := k.LoginPassword(kernel.PasswordLogin{Username: name, Password: password}); err != nil {
			t.Fatal(err)
		}
		s := waitSnapshot(t, k.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn && len(s.Devices) > 0 })
		return k, auth.Actor{AccountID: s.Account.ID, DeviceUUID: s.Device.UUID}
	}
	host, hostActor := login("policy-native", wire.OrganizationHostCapability, wire.OrganizationPolicyCapability)
	viewer, viewerActor := login("policy-legacy-viewer")
	host.Close()
	hostClock := &policyClock{}
	host.opts.Clock = hostClock
	opened, err := kernel.Open(host.opts)
	if err != nil {
		t.Fatal(err)
	}
	host.Kernel = opened
	t.Cleanup(host.Close)
	waitSnapshot(t, host.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn && len(s.Devices) > 0 })
	req := orgGrantSetup(t, f, hostActor, viewerActor)
	if err := host.SetHost(kernel.HostStatus{Sharing: true, Port: 5908}); err != nil {
		t.Fatal(err)
	}
	write := func(version int64, profile wire.OrganizationPermissionProfile) {
		t.Helper()
		out, err := viewer.WriteOrganizationPolicy(ctx, wire.OrganizationPolicyWrite{OrganizationID: req.OrganizationID,
			TargetID: req.OrganizationID, Scope: "organization", IfRevision: version, Profile: &profile})
		if err != nil || out.Revision != version+1 {
			t.Fatalf("signed policy write: %+v %v", out, err)
		}
	}
	begin := func() (kernel.ExchangeStart, kernel.ExchangeStart, *kernel.ExchangeDecision) {
		t.Helper()
		vs, err := viewer.ViewerStartOrganization(ctx, req)
		if err != nil {
			t.Fatal(err)
		}
		hs, err := host.HostStart()
		if err != nil {
			t.Fatal(err)
		}
		h1, err := host.HostStep(ctx, hs.Session, vs.Send)
		if err != nil {
			t.Fatal(err)
		}
		v2, err := viewer.ViewerStep(ctx, vs.Session, h1.Send)
		if err != nil {
			t.Fatal(err)
		}
		step, err := host.HostStep(ctx, hs.Session, v2.Send)
		if err != nil || step.Decision == nil || step.Decision.Policy == nil {
			t.Fatalf("policy missing from host confirmation: %+v %v", step, err)
		}
		return vs, hs, step.Decision
	}
	finish := func(vs, hs kernel.ExchangeStart, decision *kernel.ExchangeDecision, approved bool) string {
		t.Helper()
		id, err := auth.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			t.Fatal(err)
		}
		h2, err := host.HostFinish(hs.Session, true, &kernel.ExchangeCredential{ID: id, Key: key, Scope: decision.Scope, ExpiresAt: decision.ExpiresAt})
		if err != nil {
			t.Fatal(err)
		}
		reply, err := viewer.ViewerStep(ctx, vs.Session, h2.Send)
		if err != nil || reply.Result == nil || reply.Result.OK != approved {
			t.Fatalf("expected approval %v: %+v %v", approved, reply, err)
		}
		return id
	}
	watermark := wire.OrganizationPermissionProfile{RequireWatermark: true}
	write(0, watermark)
	view, err := viewer.ReadOrganizationPolicy(ctx, wire.OrganizationPolicyRead{OrganizationID: req.OrganizationID, MachineID: req.MachineID})
	if err != nil || view.Revision != 1 || !view.Effective.RequireWatermark {
		t.Fatalf("signed policy read: %+v %v", view, err)
	}
	vs, hs, decision := begin()
	if !decision.Policy.RequireWatermark || decision.Policy.DenyControl {
		t.Fatalf("unexpected initial policy: %+v", decision.Policy)
	}
	strict := wire.OrganizationPermissionProfile{DenyControl: true, RequireWatermark: true}
	write(1, strict)
	finish(vs, hs, decision, false)
	write(2, watermark)
	vs, hs, decision = begin()
	if decision.Policy.DenyControl {
		t.Fatal("viewer decision should allow control before tightening")
	}
	id := finish(vs, hs, decision, true)
	if state := host.OrganizationCredentialStatus(ctx, id); !state.OK || state.State != "online" {
		t.Fatalf("approved credential: %+v", state)
	}
	write(3, strict)
	if state := host.OrganizationCredentialStatus(ctx, id); state.OK || state.State != "policy_changed" {
		t.Fatalf("policy change retained a live credential: %+v", state)
	}
	vs, hs, decision = begin()
	if !decision.Policy.DenyControl {
		t.Fatal("stricter policy did not reach host")
	}
	id = finish(vs, hs, decision, true)
	offline.Store(true)
	if state := host.OrganizationCredentialStatus(ctx, id); !state.OK || state.State != "offline" {
		t.Fatalf("temporary offline lease: %+v", state)
	}
	hostClock.seconds.Store(wire.OrganizationGrantSeconds + 1)
	if state := host.OrganizationCredentialStatus(ctx, id); state.OK || state.State != "expired" {
		t.Fatalf("offline lease outlived its deadline: %+v", state)
	}
}
