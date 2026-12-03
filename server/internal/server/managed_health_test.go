package server

import (
	"net/http"
	"strings"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/mail"
)

func TestManagedHealthSignedRuntimeAndOrganizationControls(t *testing.T) {
	f := newFixture(t, true)
	account, owner := organizationFixtureAccount(t, f, "health-owner", "user")
	_, other := organizationFixtureAccount(t, f, "health-outsider", "user")
	_, member := organizationFixtureAccount(t, f, "health-member", "user")
	org := organizationCreate(t, owner, "Health tenant")
	otherOrg := organizationCreate(t, other, "Other tenant")
	code, _ := organizationInvite(t, owner, org)
	organizationWrite(t, member, organizationAccept(t, code))
	machine := f.device()
	id := machine.Device.UUID
	reservation := wire.ManagedMachineOwnerRequest{Action: wire.MachineReserve, ID: id,
		DeviceUUID: owner.Device.UUID, SignPub: machine.Device.SignPub}
	pending := signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, wire.ManagedMachineOwnerPath, reservation, http.StatusOK)
	send := func(req wire.ManagedMachineRuntimeRequest) wire.ManagedMachineStatus {
		t.Helper()
		return signed[wire.ManagedMachineStatus](t, machine, http.MethodPost, wire.ManagedMachineRuntimePath, req, http.StatusOK)
	}
	send(wire.ManagedMachineRuntimeRequest{Version: pending.Version})
	bound := signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, wire.ManagedMachineOwnerPath,
		wire.ManagedMachineOwnerRequest{ID: id, Version: pending.Version, Action: wire.MachineConfirm}, http.StatusOK)
	organizationWrite(t, owner, organizationCommand(t, "assign-machine", org, id))
	check := wire.ManagedMachineRuntimeRequest{Version: bound.Version, Role: wire.MachineAgent, HealthCapable: true}
	if got := send(check); got.HealthGrant != nil {
		t.Fatal("reporting before an administrator opts in")
	}

	const email = "health@synthetic.example"
	if _, err := f.db.Exec(`UPDATE accounts SET email=?,email_verified=1 WHERE id=?`, email, account.ID); err != nil {
		t.Fatal(err)
	}
	browser := newBrowser(f)
	browser.login("health-owner", syntheticPass, "")
	base := "/me/organizations/" + org
	path := base + "?view=health&machine=" + id
	act := func(action string) {
		t.Helper()
		browser.post(path, organizationForm(t, browser.get(path, http.StatusOK).body, action), http.StatusSeeOther)
	}
	activity := base + "/activity"
	browser.post(activity, organizationForm(t, browser.get(activity, http.StatusOK).body, "notice-on"), http.StatusSeeOther)
	hooks := base + "/webhooks"
	form := organizationForm(t, browser.get(hooks, http.StatusOK).body, "create")
	form.Set("endpoint", "https://127.0.0.1:8443/testing")
	form.Set("scope", "audit:export")
	browser.post(hooks, form, http.StatusOK)

	act("enable")
	outsider := newBrowser(f)
	outsider.login("health-outsider", syntheticPass, "")
	outsider.get(path+"&format=csv", http.StatusNotFound)
	outsider.get("/me/organizations/"+otherOrg+"?view=health&machine="+id+"&format=csv", http.StatusNotFound)
	memberBrowser := newBrowser(f)
	memberBrowser.login("health-member", syntheticPass, "")
	memberBrowser.get(path+"&format=csv", http.StatusForbidden)

	inv := wire.ManagedInventory{Platform: "windows", Architecture: "amd64", LogicalCPUs: 8, OSVersion: "10.0.22631", AgentVersion: "0.7.71"}
	sample := func(percent *int, inventory *wire.ManagedInventory) wire.ManagedMachineRuntimeRequest {
		t.Helper()
		grant := send(check).HealthGrant
		if grant == nil {
			t.Fatal("expected collection grant")
		}
		req := check
		req.Health = &wire.ManagedHealthSample{Epoch: grant.Epoch, CollectedAt: f.now.Load(), Inventory: inventory, DiskFree: percent}
		return req
	}
	next := func(delta int64) {
		f.now.Add(delta)
	}
	assertEvents := func(pressure, recovered int) {
		t.Helper()
		var p, r int
		err := f.db.QueryRow(`SELECT COUNT(CASE WHEN a.action='organization.health.disk-pressure' THEN 1 END),
			COUNT(CASE WHEN a.action='organization.health.disk-recovered' THEN 1 END)
			FROM organization_webhook_deliveries j JOIN audit a ON a.id=j.audit_id WHERE j.destination=?`, form.Get("id")).Scan(&p, &r)
		if err != nil || p != pressure || r != recovered {
			t.Fatalf("disk notifications pressure=%d recovery=%d: %v", p, r, err)
		}
	}
	assertPage := func(fragment string) {
		t.Helper()
		if body := browser.get(path, http.StatusOK).body; !strings.Contains(body, fragment) {
			t.Fatalf("health page missing %q", fragment)
		}
	}
	assertPage("等待首次采集")
	low, mid, high := 9, 12, 20
	req := sample(&low, &inv)
	send(req)
	send(req)
	assertEvents(1, 0)
	assertPage("9%")
	if err := f.service.Organizations.DeliverNotice(t.Context(), f.mail); err != nil ||
		!strings.Contains(f.mail.last(email, mail.OrganizationDiskPressure), id) {
		t.Fatalf("pressure email: %v", err)
	}
	next(300)
	send(sample(nil, nil))
	assertPage("磁盘采集失败")
	next(300)
	send(sample(&mid, nil))
	assertEvents(1, 0)
	next(300)
	recoverReq := sample(&high, nil)
	send(recoverReq)
	send(recoverReq)
	assertEvents(1, 1)
	assertPage("已恢复")
	if body := browser.get(path+"&format=csv", http.StatusOK).body; !strings.Contains(body, "20,recovered,windows,amd64,8,10.0.22631,0.7.71") {
		t.Fatalf("incremental inventory or recovery missing from CSV: %q", body)
	}

	next(300)
	stale := sample(&low, nil)
	offline := check
	offline.Role = wire.MachineOffline
	offline.Health = stale.Health
	send(offline)
	assertPage("数据已过期")
	stale.Health.CollectedAt = f.now.Load()
	send(stale)
	send(stale)
	assertEvents(1, 1)
	act("quiet")
	send(sample(&low, nil))
	assertEvents(1, 1)
	next(300)
	act("resume")
	send(sample(&low, nil))
	assertEvents(2, 1)
	next(300)
	if err := f.service.Devices.SweepManagedMachines(t.Context()); err != nil {
		t.Fatal(err)
	}
	var offlineEvents int
	if err := f.db.QueryRow(`SELECT COUNT(*) FROM audit WHERE organization_id=? AND action='organization.health.agent-offline'`, org).Scan(&offlineEvents); err != nil || offlineEvents != 2 {
		t.Fatalf("explicit and expired lease notifications: %d, %v", offlineEvents, err)
	}
	// Fill the tenant's disk notification window, leaving the synthetic rows outside both delivery queues.
	if _, err := f.db.Exec(`WITH RECURSIVE series(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM series WHERE n<30)
		INSERT INTO audit(at,actor_kind,actor_id,action,target,ip,detail_json,organization_id)
		SELECT ?,'fixture','','pending','','','{}',? FROM series`, f.now.Load(), org); err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.Exec(`UPDATE audit SET action='organization.health.disk-pressure' WHERE actor_kind='fixture' AND organization_id=?`, org); err != nil {
		t.Fatal(err)
	}
	send(sample(&high, nil))
	assertPage("已恢复")
	assertEvents(2, 1)
	next(300)
	send(sample(&high, nil))
	assertEvents(2, 2)

	organizationWrite(t, owner, organizationCommand(t, "release-machine", org, id))
	if got := send(check); got.HealthGrant != nil {
		t.Fatal("released machine retained reporting authorization")
	}
	browser.get(path+"&format=csv", http.StatusNotFound)
	var remaining, pendingJobs int
	err := f.db.QueryRow(`SELECT (SELECT COUNT(*) FROM organization_machine_health),
		(SELECT COUNT(*) FROM organization_webhook_deliveries j JOIN audit a ON a.id=j.audit_id
		WHERE j.state='pending' AND a.action LIKE 'organization.health.%')`).Scan(&remaining, &pendingJobs)
	if err != nil || remaining != 0 || pendingJobs != 0 {
		t.Fatalf("unbinding kept %d snapshots and %d queued jobs: %v", remaining, pendingJobs, err)
	}
}
