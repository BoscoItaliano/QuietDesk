package server

import (
	"net/http"
	"sync"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
	"quietdesk/server/internal/testclient"
)

func organizationCommand(t *testing.T, action, org, target string) wire.OrganizationWriteRequest {
	t.Helper()
	id, err := auth.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return wire.OrganizationWriteRequest{MutationID: id, Action: action, OrganizationID: org, TargetID: target}
}

func organizationToken(t *testing.T) string {
	t.Helper()
	code, err := auth.RandomToken()
	if err != nil {
		t.Fatal(err)
	}
	return code
}

func organizationWrite(t *testing.T, client *testclient.Client, command wire.OrganizationWriteRequest) string {
	t.Helper()
	return signed[wire.OrganizationWriteReply](t, client, http.MethodPost, wire.OrganizationWritePath, command, http.StatusOK).ID
}

func organizationList(t *testing.T, client *testclient.Client, org, view, after string) wire.OrganizationPage {
	t.Helper()
	return signed[wire.OrganizationPage](t, client, http.MethodPost, wire.OrganizationListPath,
		wire.OrganizationListRequest{OrganizationID: org, View: view, After: after}, http.StatusOK)
}

func organizationFixtureAccount(t *testing.T, f *fixture, name, role string) (wire.AccountSummary, *testclient.Client) {
	t.Helper()
	account, err := f.service.Accounts.CreateAccount(t.Context(), accounts.NewAccount{Username: name, Password: syntheticPass}, role, "")
	if err != nil {
		t.Fatal(err)
	}
	client := f.device()
	f.logIn(client, name)
	return account, client
}

func organizationCreate(t *testing.T, client *testclient.Client, name string) string {
	t.Helper()
	req := organizationCommand(t, "create", "", "")
	req.Name = name
	org := organizationWrite(t, client, req)
	if retried := organizationWrite(t, client, req); org != retried {
		t.Fatal("retry created another organization")
	}
	req.Name += " changed"
	fail(t, client, http.MethodPost, wire.OrganizationWritePath, req, wire.CodeOrganizationConflict)
	return org
}

func organizationInvite(t *testing.T, manager *testclient.Client, org string) (code, id string) {
	t.Helper()
	req := organizationCommand(t, "issue-invite", org, "")
	req.InviteCode = organizationToken(t)
	return req.InviteCode, organizationWrite(t, manager, req)
}

func organizationAccept(t *testing.T, code string) wire.OrganizationWriteRequest {
	t.Helper()
	req := organizationCommand(t, "accept", "", "")
	req.InviteCode = code
	return req
}

func organizationBind(t *testing.T, f *fixture, owner *testclient.Client) string {
	t.Helper()
	machine := f.device()
	req := wire.ManagedMachineOwnerRequest{Action: wire.MachineReserve, ID: machine.Device.UUID,
		DeviceUUID: owner.Device.UUID, SignPub: machine.Device.SignPub}
	pending := signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, wire.ManagedMachineOwnerPath, req, http.StatusOK)
	signed[wire.ManagedMachineStatus](t, machine, http.MethodPost, wire.ManagedMachineRuntimePath,
		wire.ManagedMachineRuntimeRequest{Version: pending.Version}, http.StatusOK)
	req = wire.ManagedMachineOwnerRequest{Action: wire.MachineConfirm, ID: machine.Device.UUID, Version: pending.Version}
	return signed[wire.ManagedMachineStatus](t, owner, http.MethodPost, wire.ManagedMachineOwnerPath, req, http.StatusOK).ID
}

func TestOrganizationIsolationMembershipAndDeletion(t *testing.T) {
	f := newFixture(t, false)
	first, a := organizationFixtureAccount(t, f, "tenant-one", "user")
	_, b := organizationFixtureAccount(t, f, "tenant-two", "user")
	candidate, c := organizationFixtureAccount(t, f, "tenant-member", "user")
	_, root := organizationFixtureAccount(t, f, "tenant-site-admin", "admin")
	oa, ob := organizationCreate(t, a, "One"), organizationCreate(t, b, "Two")
	ma, mb := organizationBind(t, f, a), organizationBind(t, f, b)
	if _, err := f.db.Exec(`UPDATE devices SET name='Identical' WHERE uuid IN (?,?)`, a.Device.UUID, b.Device.UUID); err != nil {
		t.Fatal(err)
	}
	for _, item := range []struct {
		client       *testclient.Client
		org, machine string
	}{{a, oa, ma}, {b, ob, mb}} {
		if page := organizationList(t, item.client, item.org, "personal-machines", ""); len(page.Entries) != 1 {
			t.Fatalf("legacy binding missing: %+v", page)
		}
		organizationWrite(t, item.client, organizationCommand(t, "assign-machine", item.org, item.machine))
		got := organizationList(t, item.client, item.org, "machines", "")
		if len(got.Entries) != 1 || got.Entries[0].ID != item.machine || got.Entries[0].Name != "Identical" {
			t.Fatalf("tenant inventory: %+v", got)
		}
	}
	for _, outsider := range []*testclient.Client{b, root} {
		fail(t, outsider, http.MethodPost, wire.OrganizationListPath,
			wire.OrganizationListRequest{OrganizationID: oa, View: "machines"}, wire.CodeNotFound)
	}
	group := organizationCommand(t, "create-group", ob, "")
	group.Name = "Group"
	foreignGroup := organizationWrite(t, b, group)
	move := organizationCommand(t, "move-machine", oa, ma)
	move.GroupID = foreignGroup
	fail(t, a, http.MethodPost, wire.OrganizationWritePath, move, wire.CodeNotFound)
	fail(t, a, http.MethodPost, wire.OrganizationWritePath, organizationCommand(t, "leave", oa, ""), wire.CodeOrganizationConflict)
	code, _ := organizationInvite(t, a, oa)
	organizationWrite(t, c, organizationAccept(t, code))
	role := organizationCommand(t, "set-role", oa, candidate.ID)
	role.Role = wire.OrganizationAdmin
	organizationWrite(t, a, role)
	fail(t, c, http.MethodPost, wire.OrganizationWritePath, organizationCommand(t, "remove-member", oa, first.ID), wire.CodeOrganizationConflict)
	organizationWrite(t, a, organizationCommand(t, "transfer", oa, candidate.ID))
	if page := organizationList(t, a, oa, "members", ""); page.Organization.OwnerID != candidate.ID || page.Organization.Role != wire.OrganizationAdmin {
		t.Fatalf("transfer result: %+v", page.Organization)
	}
	organizationWrite(t, a, organizationCommand(t, "leave", oa, ""))
	if got := organizationList(t, c, oa, "machines", ""); len(got.Entries) != 0 {
		t.Fatalf("departed custodian machine retained: %+v", got)
	}
	if _, err := organizations.Machine(t.Context(), f.db, oa, ma); err == nil {
		t.Fatal("departed machine resolved as a tenant resource")
	}
	organizationWrite(t, c, organizationCommand(t, "assign-machine", oa, organizationBind(t, f, c)))
	rejoinCode, _ := organizationInvite(t, c, oa)
	organizationWrite(t, a, organizationAccept(t, rejoinCode))
	organizationWrite(t, a, organizationCommand(t, "assign-machine", oa, ma))
	dissolvedGroup := organizationCommand(t, "create-group", oa, "")
	dissolvedGroup.Name = "Dissolved group"
	move = organizationCommand(t, "move-machine", oa, ma)
	move.GroupID = organizationWrite(t, c, dissolvedGroup)
	organizationWrite(t, c, move)
	if err := f.service.Accounts.Delete(t.Context(), candidate.ID, ""); err != nil {
		t.Fatal(err)
	}
	if page := organizationList(t, b, ob, "machines", ""); len(page.Entries) != 1 || page.Entries[0].ID != mb {
		t.Fatal("unrelated tenant changed on account deletion")
	}
	if got := organizationList(t, a, "", "organizations", ""); len(got.Entries) != 0 {
		t.Fatal("deleting owner retained surviving member's organization")
	}
	survivorOrg := organizationCreate(t, a, "Survivor")
	if got := organizationList(t, a, survivorOrg, "personal-machines", ""); len(got.Entries) != 1 || got.Entries[0].ID != ma {
		t.Fatal("deleting owner changed surviving member's personal machine identity")
	}
	var remaining int
	if err := f.db.QueryRow(`SELECT count(*) FROM organizations WHERE id=?`, oa).Scan(&remaining); err != nil || remaining != 0 {
		t.Fatalf("deleting sole owner left organization behind: %d (%v)", remaining, err)
	}
	f.assertLogSafe(code)
}

type organizationWriteResult struct {
	index, status int
	err           error
}

func concurrentOrganizationWrites(t *testing.T, clients []*testclient.Client, commands []wire.OrganizationWriteRequest) <-chan organizationWriteResult {
	t.Helper()
	results := make(chan organizationWriteResult, len(clients))
	start := make(chan struct{})
	var ready sync.WaitGroup
	ready.Add(len(clients))
	for i, client := range clients {
		go func() {
			ready.Done()
			<-start
			res, err := client.Do(t.Context(), http.MethodPost, wire.APIPrefix+wire.OrganizationWritePath, commands[i])
			status := 0
			if err == nil {
				status = res.StatusCode
				res.Body.Close()
			}
			results <- organizationWriteResult{i, status, err}
		}()
	}
	ready.Wait()
	close(start)
	return results
}

func TestOrganizationConcurrentInviteAndPagination(t *testing.T) {
	f := newFixture(t, false)
	_, owner := organizationFixtureAccount(t, f, "race-owner", "user")
	_, a := organizationFixtureAccount(t, f, "race-first", "user")
	_, b := organizationFixtureAccount(t, f, "race-second", "user")
	org := organizationCreate(t, owner, "Race")
	code, _ := organizationInvite(t, owner, org)
	commands := []wire.OrganizationWriteRequest{organizationAccept(t, code), organizationAccept(t, code)}
	clients := []*testclient.Client{a, b}
	results := concurrentOrganizationWrites(t, clients, commands)
	accepted, rejected := -1, 0
	for range 2 {
		r := <-results
		switch {
		case r.err != nil:
			t.Fatal(r.err)
		case r.status == http.StatusOK && accepted == -1:
			accepted = r.index
		case r.status == http.StatusGone:
			rejected++
		default:
			t.Fatalf("unexpected concurrent response: %+v", r)
		}
	}
	if accepted == -1 || rejected != 1 || len(organizationList(t, owner, org, "members", "").Entries) != 2 {
		t.Fatal("invite was not consumed exactly once")
	}
	if got := organizationWrite(t, clients[accepted], commands[accepted]); got != org {
		t.Fatal("acceptance retry did not recover the result")
	}
	for range organizations.PageSize + 1 {
		req := organizationCommand(t, "create-group", org, "")
		req.Name = "Group"
		organizationWrite(t, owner, req)
	}
	page := organizationList(t, owner, org, "groups", "")
	next := organizationList(t, owner, org, "groups", page.Next)
	if len(page.Entries) != organizations.PageSize || len(next.Entries) != 1 || next.Next != "" ||
		next.Entries[0].ID <= page.Entries[len(page.Entries)-1].ID {
		t.Fatalf("incorrect cursor: first count %d next %+v", len(page.Entries), next)
	}
}

func TestOrganizationConcurrentOwnershipTransfer(t *testing.T) {
	f := newFixture(t, false)
	first, owner := organizationFixtureAccount(t, f, "transfer-owner", "user")
	a, aDevice := organizationFixtureAccount(t, f, "transfer-first", "user")
	b, bDevice := organizationFixtureAccount(t, f, "transfer-second", "user")
	org := organizationCreate(t, owner, "Concurrent ownership")
	for _, device := range []*testclient.Client{aDevice, bDevice} {
		code, _ := organizationInvite(t, owner, org)
		organizationWrite(t, device, organizationAccept(t, code))
	}
	before := organizationList(t, owner, org, "members", "").Organization.Revision
	targets := []string{a.ID, b.ID}
	commands := []wire.OrganizationWriteRequest{
		organizationCommand(t, "transfer", org, a.ID),
		organizationCommand(t, "transfer", org, b.ID),
	}
	results := concurrentOrganizationWrites(t, []*testclient.Client{owner, owner}, commands)
	winner, rejected := -1, 0
	for range 2 {
		r := <-results
		switch {
		case r.err != nil:
			t.Fatal(r.err)
		case r.status == http.StatusOK && winner == -1:
			winner = r.index
		case r.status == http.StatusForbidden:
			rejected++
		default:
			t.Fatalf("unexpected concurrent transfer response: %+v", r)
		}
	}
	if winner == -1 || rejected != 1 {
		t.Fatal("exactly one transfer must commit")
	}
	after := organizationList(t, owner, org, "members", "")
	if after.Organization.OwnerID != targets[winner] || after.Organization.Role != wire.OrganizationAdmin ||
		after.Organization.Revision <= before || len(after.Entries) != 3 {
		t.Fatalf("invalid organization after transfer: %+v", after)
	}
	organizationWrite(t, owner, commands[winner])
	if err := f.service.Accounts.Delete(t.Context(), first.ID, ""); err != nil {
		t.Fatal(err)
	}
	newOwner := []*testclient.Client{aDevice, bDevice}[winner]
	if got := organizationList(t, newOwner, org, "members", ""); got.Organization.Role != wire.OrganizationOwner || len(got.Entries) != 2 {
		t.Fatalf("deleting former owner altered current ownership: %+v", got)
	}
}
