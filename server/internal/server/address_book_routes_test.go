package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/testclient"
)

func TestAddressBookSignedIsolationAndIdentity(t *testing.T) {
	f := newFixture(t, false)
	home, other := f.create("address-book-home"), f.create("address-book-other")
	a, b := f.device(), f.device()
	f.logIn(a, home.Username)
	f.logIn(b, other.Username)
	scope := wire.AddressBookScope{ServerID: f.issuer, AccountID: home.ID}
	otherScope := wire.AddressBookScope{ServerID: f.issuer, AccountID: other.ID}
	pull := func(client *testclient.Client, scope wire.AddressBookScope, after int64) wire.AddressBookPage {
		t.Helper()
		return signed[wire.AddressBookPage](t, client, http.MethodPost, wire.AddressBookPullPath,
			wire.AddressBookPullRequest{Scope: scope, After: after}, http.StatusOK)
	}
	write := func(client *testclient.Client, req wire.AddressBookWriteRequest) wire.AddressBookWriteReply {
		t.Helper()
		return signed[wire.AddressBookWriteReply](t, client, http.MethodPost, wire.AddressBookWritePath, req, http.StatusOK)
	}
	dir := signed[wire.DirectoryResponse](t, a, http.MethodGet, "/devices", nil, http.StatusOK)
	if len(dir.Devices) != 1 || dir.Devices[0].UUID != a.Device.UUID || len(pull(a, scope, 0).Entries) != 0 {
		t.Fatalf("original directory missing when book is empty: %+v", dir.Devices)
	}
	m := f.device()
	reserved := signed[wire.ManagedMachineStatus](t, a, http.MethodPost, wire.ManagedMachineOwnerPath,
		wire.ManagedMachineOwnerRequest{Action: wire.MachineReserve, ID: m.Device.UUID, DeviceUUID: a.Device.UUID, SignPub: m.Device.SignPub},
		http.StatusOK)
	signed[wire.ManagedMachineStatus](t, m, http.MethodPost, wire.ManagedMachineRuntimePath,
		wire.ManagedMachineRuntimeRequest{Version: reserved.Version}, http.StatusOK)
	projection := signed[wire.ManagedMachineStatus](t, a, http.MethodPost, wire.ManagedMachineOwnerPath,
		wire.ManagedMachineOwnerRequest{Action: wire.MachineConfirm, ID: m.Device.UUID, Version: reserved.Version}, http.StatusOK)
	personal := dir.Devices[0].Reference()
	machine := projection.Reference()
	req := wire.AddressBookWriteRequest{Scope: scope, MutationID: f.device().Device.UUID, Ref: personal,
		Value: &wire.AddressBookFields{Alias: "Personal"}}
	personalEntry := write(a, req).Applied
	machineReq := req
	machineReq.Ref, machineReq.MutationID = machine, f.device().Device.UUID
	machineReq.Value = &wire.AddressBookFields{Alias: "Managed"}
	machineEntry := write(a, machineReq).Applied
	page := pull(a, scope, 0)
	if personalEntry == nil || machineEntry == nil || len(page.Entries) != 2 ||
		page.Entries[0].Ref != personal || page.Entries[1].Ref != machine ||
		page.Entries[0].Value.Alias != "Personal" || page.Entries[1].Value.Alias != "Managed" {
		t.Fatalf("two identities of the same machine were conflated: %+v", page)
	}
	fail(t, b, http.MethodPost, wire.AddressBookPullPath, wire.AddressBookPullRequest{Scope: scope}, wire.CodeBadRequest)
	fail(t, b, http.MethodPost, wire.AddressBookWritePath, req, wire.CodeBadRequest)
	req.Scope = otherScope
	fail(t, b, http.MethodPost, wire.AddressBookWritePath, req, wire.CodeNotFound)
	machineReq.Scope = otherScope
	fail(t, b, http.MethodPost, wire.AddressBookWritePath, machineReq, wire.CodeNotFound)
	fail(t, m, http.MethodPost, wire.AddressBookPullPath, wire.AddressBookPullRequest{Scope: scope}, wire.CodeDeviceRevoked)
	req.Scope, req.BaseVersion = scope, personalEntry.Version
	fail(t, a, http.MethodPost, wire.AddressBookWritePath, req, wire.CodeBadRequest)
	req.MutationID, req.Value = f.device().Device.UUID, nil
	fail(t, a, http.MethodPost, wire.AddressBookWritePath, req, wire.CodeBadRequest)
	for _, field := range []string{"password", "privateKey", "pairingSecret", "inviteTicket"} {
		payload := map[string]any{"scope": scope, "mutationID": req.MutationID,
			"ref": personal, "baseVersion": personalEntry.Version, "value": map[string]any{field: "fixture"}}
		fail(t, a, http.MethodPost, wire.AddressBookWritePath, payload, wire.CodeBadRequest)
	}
	foreignGroup := write(a, wire.AddressBookWriteRequest{Scope: scope, MutationID: f.device().Device.UUID,
		Ref:   wire.DeviceReference{Kind: wire.AddressBookGroup, ID: f.device().Device.UUID},
		Value: &wire.AddressBookFields{Name: "Private group"}}).Applied
	if foreignGroup == nil {
		t.Fatal("missing group receipt")
	}
	fail(t, b, http.MethodPost, wire.AddressBookWritePath, wire.AddressBookWriteRequest{Scope: otherScope,
		MutationID: f.device().Device.UUID, Ref: wire.DeviceReference{Kind: wire.DeviceReferencePersonal, ID: b.Device.UUID},
		Value: &wire.AddressBookFields{GroupID: foreignGroup.Ref.ID}}, wire.CodeNotFound)
	if got := pull(a, scope, page.Cursor); len(got.Entries) != 1 || !reflect.DeepEqual(got.Entries[0], *foreignGroup) {
		t.Fatalf("rejected writes changed book: %+v", got)
	}
}

func TestAddressBookConcurrentWritesAndPagination(t *testing.T) {
	f := newFixture(t, false)
	home := f.create("paged-book")
	a, b := f.device(), f.device()
	f.logIn(a, home.Username)
	f.logIn(b, home.Username)
	scope := wire.AddressBookScope{ServerID: f.issuer, AccountID: home.ID}
	req := wire.AddressBookWriteRequest{Scope: scope,
		Ref: wire.DeviceReference{Kind: "group", ID: f.device().Device.UUID}, MutationID: f.device().Device.UUID,
		Value: &wire.AddressBookFields{Name: "Original"}}
	entry := signed[wire.AddressBookWriteReply](t, a, http.MethodPost, wire.AddressBookWritePath, req, http.StatusOK).Applied
	if entry == nil {
		t.Fatal("missing create receipt")
	}
	req.BaseVersion = entry.Version
	type outcome struct {
		request wire.AddressBookWriteRequest
		reply   wire.AddressBookWriteReply
		err     error
	}
	start := make(chan struct{})
	results := make(chan outcome, 2)
	for i, client := range []*testclient.Client{a, b} {
		edit := req
		edit.MutationID = f.device().Device.UUID
		edit.Value = &wire.AddressBookFields{Name: fmt.Sprintf("Edit %d", i)}
		go func() {
			<-start
			res := outcome{request: edit}
			response, err := client.Do(t.Context(), http.MethodPost, wire.APIPrefix+wire.AddressBookWritePath, edit)
			switch {
			case err != nil:
				res.err = err
			default:
				defer response.Body.Close()
				if response.StatusCode != http.StatusOK {
					res.err = fmt.Errorf("status %d", response.StatusCode)
				} else {
					res.err = json.NewDecoder(response.Body).Decode(&res.reply)
				}
			}
			results <- res
		}()
	}
	close(start)
	first, second := <-results, <-results
	if first.err != nil || second.err != nil {
		t.Fatalf("parallel writes failed: %v, %v", first.err, second.err)
	}
	if first.reply.Applied == nil {
		first, second = second, first
	}
	if first.reply.Applied == nil || second.reply.Applied != nil || second.reply.Conflict == nil ||
		!reflect.DeepEqual(second.reply.Conflict.Current, *first.reply.Applied) ||
		!reflect.DeepEqual(second.reply.Conflict.Proposed, second.request) {
		t.Fatalf("expected one writer and one conflict: %+v, %+v", first, second)
	}
	req.BaseVersion = 0
	for i := range 64 {
		req.Ref.ID = f.device().Device.UUID
		req.MutationID = f.device().Device.UUID
		req.Value = &wire.AddressBookFields{Name: fmt.Sprintf("Group %d", i)}
		signed[wire.AddressBookWriteReply](t, a, http.MethodPost, wire.AddressBookWritePath, req, http.StatusOK)
	}
	pull := func(after int64) wire.AddressBookPage {
		t.Helper()
		return signed[wire.AddressBookPage](t, b, http.MethodPost, wire.AddressBookPullPath,
			wire.AddressBookPullRequest{Scope: scope, After: after}, http.StatusOK)
	}
	p1 := pull(0)
	if !p1.More || p1.Reset || len(p1.Entries) != 64 || p1.Entries[0].Version != first.reply.Applied.Version {
		t.Fatalf("unexpected first page: len %d, cursor %d, more %v", len(p1.Entries), p1.Cursor, p1.More)
	}
	// An entry already delivered in page one is edited between page requests.
	req.Ref = p1.Entries[0].Ref
	req.BaseVersion = p1.Entries[0].Version
	req.MutationID = f.device().Device.UUID
	req.Value = nil
	req.Delete = true
	latest := signed[wire.AddressBookWriteReply](t, a, http.MethodPost, wire.AddressBookWritePath, req, http.StatusOK).Applied
	p2 := pull(p1.Cursor)
	if latest == nil || p2.More || len(p2.Entries) != 2 || p2.Entries[0].Version <= p1.Cursor ||
		!reflect.DeepEqual(p2.Entries[1], *latest) || !p2.Entries[1].Deleted || p2.Cursor != latest.Version {
		t.Fatalf("pagination skipped a concurrent tombstone: %+v", p2)
	}
	if reset := pull(p2.Cursor + 100); !reset.Reset || len(reset.Entries) != 64 || !reset.More {
		t.Fatalf("ahead cursor must request rebuild: %+v", reset)
	}
}
