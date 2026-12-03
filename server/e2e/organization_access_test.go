package e2e

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
)

func TestDelegatedOrganizationPolicyKernel(t *testing.T) {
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
	host, hostActor := login("delegation-host", wire.OrganizationHostCapability, wire.OrganizationPolicyCapability)
	viewer, viewerActor := login("delegation-viewer")
	host.Close()
	hostClock := &policyClock{}
	host.opts.Clock = hostClock
	reopened, err := kernel.Open(host.opts)
	if err != nil {
		t.Fatal(err)
	}
	host.Kernel = reopened
	t.Cleanup(host.Close)
	waitSnapshot(t, host.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn })
	if err := host.SetHost(kernel.HostStatus{Sharing: true, Port: 5908}); err != nil {
		t.Fatal(err)
	}

	target := orgGrantTarget(t, f, hostActor)
	org := target.OrganizationID
	group := writeOrgFixture(t, f, hostActor, wire.OrganizationWriteRequest{OrganizationID: org, Action: "create-group", Name: "Support"})
	writeOrgFixture(t, f, hostActor, wire.OrganizationWriteRequest{
		OrganizationID: org, Action: "move-machine", GroupID: group, TargetID: target.MachineID,
	})
	svc := f.service.Organizations
	if _, err := svc.WritePolicy(ctx, hostActor, wire.OrganizationPolicyWrite{OrganizationID: org,
		TargetID: group, Scope: "group", Profile: &wire.OrganizationPermissionProfile{DenyControl: true}}); err != nil {
		t.Fatal(err)
	}
	now := svc.Clock.Now()
	if err := svc.CreateDelegation(ctx, hostActor, org, organizations.Delegation{GroupID: group, AccountID: viewerActor.AccountID,
		DeviceUUID: viewerActor.DeviceUUID, Source: "127.0.0.0/8", StartsAt: now.Unix(), EndsAt: now.Add(time.Hour).Unix()}); err != nil {
		t.Fatal(err)
	}
	read := func(ctx context.Context) organizations.AccessPage {
		t.Helper()
		page, err := svc.ReadAccess(ctx, hostActor, org, "", "")
		if err != nil || len(page.Delegations) != 1 {
			t.Fatalf("read access: %+v (%v)", page, err)
		}
		return page
	}
	approve := func() string {
		t.Helper()
		d := read(ctx).Delegations[0]
		if err := svc.RequestAccess(ctx, viewerActor, org, d.ID, target.MachineID, 1); err != nil {
			t.Fatal(err)
		}
		for _, p := range read(ctx).Requests {
			if p.State == "pending" {
				if err := svc.ReviewAccess(ctx, hostActor, org, p.ID, "approved"); err != nil {
					t.Fatal(err)
				}
				return p.ID
			}
		}
		t.Fatal("no pending approval")
		return ""
	}
	exchange := func(allow bool) string {
		t.Helper()
		vs, err := viewer.ViewerStartOrganization(ctx, target)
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
		decision := step.Decision
		if err != nil || decision == nil || decision.Action != "confirm" || decision.Policy == nil || !decision.Policy.DenyControl {
			t.Fatalf("host omitted local confirmation or strict policy: %+v (%v)", step, err)
		}
		var credential *kernel.ExchangeCredential
		if allow {
			id, err := auth.NewUUID()
			if err != nil {
				t.Fatal(err)
			}
			credential = &kernel.ExchangeCredential{ID: id, Key: make([]byte, 32), Scope: decision.Scope, ExpiresAt: decision.ExpiresAt}
		}
		h2, err := host.HostFinish(hs.Session, allow, credential)
		if err != nil {
			t.Fatal(err)
		}
		result, err := viewer.ViewerStep(ctx, vs.Session, h2.Send)
		if err != nil || result.Result == nil || result.Result.OK != allow {
			t.Fatalf("host confirmation result: %+v (%v)", result, err)
		}
		if credential == nil {
			return ""
		}
		return credential.ID
	}
	approve()
	exchange(false)
	approval := approve()
	credential := exchange(true)
	if status := host.OrganizationCredentialStatus(ctx, credential); !status.OK || status.State != "online" {
		t.Fatalf("approved credential: %+v", status)
	}
	if err := svc.ReviewAccess(ctx, hostActor, org, approval, "revoked"); err != nil {
		t.Fatal(err)
	}
	if status := host.OrganizationCredentialStatus(ctx, credential); status.OK || status.State != "revoked" {
		t.Fatalf("in-flight credential survived approval revocation: %+v", status)
	}
	approve()
	credential = exchange(true)
	offline.Store(true)
	if status := host.OrganizationCredentialStatus(ctx, credential); !status.OK || status.State != "offline" {
		t.Fatalf("temporary offline status: %+v", status)
	}
	hostClock.seconds.Store(61)
	if status := host.OrganizationCredentialStatus(ctx, credential); status.OK || status.State != "expired" {
		t.Fatalf("offline credential survived approval deadline: %+v", status)
	}
}
