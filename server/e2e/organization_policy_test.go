package e2e

import (
	"testing"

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
}
