package e2e

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path/filepath"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/account/kernel/bridge"
	"quietdesk/account/wire"
	"quietdesk/server/internal/accounts"
	"quietdesk/server/internal/auth"
)

func TestAddressBookBridgeSyncConflictAndLogout(t *testing.T) {
	f := runServer(t)
	ctx := t.Context()
	options := func() kernel.Options {
		return kernel.Options{StateDir: filepath.Join(t.TempDir(), "account"), DefaultServer: f.url, AllowLoopbackHTTP: true, Clock: quickPoll{}}
	}
	open := func(opts kernel.Options, platform string) *bridge.Bridge {
		t.Helper()
		b := bridge.New(opts)
		t.Cleanup(b.Close)
		start := bridge.StartParams{
			StorageKey:    base64.StdEncoding.EncodeToString(make([]byte, 32)),
			Device:        kernel.DeviceMetadata{Name: "Shared display name", Platform: platform, AppVersion: "0.8.0"},
			DefaultServer: f.url, Foreground: new(bool),
		}
		if _, err := b.Start(start); err != nil {
			t.Fatal(err)
		}
		return b
	}
	call := func(b *bridge.Bridge, op string, params any, expectedError string, result any) {
		t.Helper()
		request, err := json.Marshal(map[string]any{"id": 73, "op": op, "params": params})
		if err != nil {
			t.Fatal(err)
		}
		raw := b.DispatchJSON(ctx, request)
		var response struct {
			ID     uint64          `json:"id"`
			Result json.RawMessage `json:"result"`
			Error  *kernel.Error   `json:"error"`
		}
		if err := json.Unmarshal(raw, &response); err != nil || response.ID != 73 {
			t.Fatalf("%s: %s (%v)", op, raw, err)
		}
		if response.Error != nil {
			if response.Error.Code != expectedError || len(response.Result) != 0 {
				t.Fatalf("%s: %s", op, raw)
			}
			return
		}
		if expectedError != "" {
			t.Fatalf("%s wanted %s, received %s", op, expectedError, raw)
		}
		if result != nil {
			if err := json.Unmarshal(response.Result, result); err != nil {
				t.Fatalf("%s: %s (%v)", op, raw, err)
			}
		}
	}
	login := func(b *bridge.Bridge, username string) kernel.Snapshot {
		t.Helper()
		call(b, "account.login.password", kernel.PasswordLogin{Username: username, Password: password}, "", nil)
		for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline); {
			var state kernel.Snapshot
			call(b, "account.state", struct{}{}, "", &state)
			if state.Phase == kernel.LoggedIn {
				return state
			}
			if state.Phase == kernel.LoggedOut && state.Login.Error != nil {
				t.Fatal(state.Login.Error)
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatal("bridge login timed out")
		return kernel.Snapshot{}
	}
	const home, other = "address-book-home", "address-book-other"
	for _, username := range []string{home, other} {
		if _, err := f.service.Accounts.CreateAdmin(ctx, accounts.NewAccount{Username: username, Password: password}); err != nil {
			t.Fatal(err)
		}
	}
	var offlineNetwork atomic.Bool
	dialer := &net.Dialer{Timeout: time.Second}
	offlineOpts := options()
	offlineOpts.Transport = &http.Transport{DisableKeepAlives: true, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if offlineNetwork.Load() {
			return nil, errors.New("synthetic device disconnected")
		}
		return dialer.DialContext(ctx, network, address)
	}}
	a, b, c := open(options(), "macos"), open(offlineOpts, "android"), open(options(), "ios")
	windows, iphone := open(options(), "windows"), open(options(), "ios")
	state := login(a, home)
	mobileState := login(b, home)
	windowsState := login(windows, home)
	login(iphone, home)
	otherState := login(c, other)
	if !state.Server.Features.AddressBook || state.Device.Name != otherState.Device.Name {
		t.Fatal("fixture did not advertise the address book or generate same-name devices")
	}
	scope := func(b *bridge.Bridge) wire.AddressBookScope {
		t.Helper()
		var got wire.AddressBookScope
		call(b, "account.addressBook.scope", struct{}{}, "", &got)
		return got
	}
	homeScope, otherScope := scope(a), scope(c)
	pull := func(b *bridge.Bridge, s wire.AddressBookScope, after int64) wire.AddressBookPage {
		t.Helper()
		var page wire.AddressBookPage
		call(b, "account.addressBook.pull", wire.AddressBookPullRequest{Scope: s, After: after}, "", &page)
		return page
	}
	write := func(b *bridge.Bridge, request wire.AddressBookWriteRequest) wire.AddressBookWriteReply {
		t.Helper()
		var reply wire.AddressBookWriteReply
		call(b, "account.addressBook.write", request, "", &reply)
		return reply
	}
	uuid := func() string {
		t.Helper()
		id, err := auth.NewUUID()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	group := wire.DeviceReference{Kind: "group", ID: uuid()}
	personal := wire.DeviceReference{Kind: "personal", ID: state.Device.UUID}
	if page := pull(b, homeScope, 0); page.Cursor != 0 || page.Entries == nil || len(page.Entries) != 0 {
		t.Fatalf("old account should start empty, received %+v", page)
	}
	makeRequest := func(ref wire.DeviceReference, base int64, value *wire.AddressBookFields) wire.AddressBookWriteRequest {
		return wire.AddressBookWriteRequest{Scope: homeScope, Ref: ref, MutationID: uuid(), BaseVersion: base, Value: value, Delete: value == nil}
	}
	mustApply := func(b *bridge.Bridge, req wire.AddressBookWriteRequest) wire.AddressBookEntry {
		t.Helper()
		reply := write(b, req)
		if reply.Applied == nil || reply.Conflict != nil {
			t.Fatalf("expected applied receipt, got %+v", reply)
		}
		return *reply.Applied
	}
	createdGroup := mustApply(a, makeRequest(group, 0, &wire.AddressBookFields{Name: "Workshop"}))
	create := makeRequest(personal, 0, &wire.AddressBookFields{Alias: "Original", GroupID: group.ID, Tags: []string{"lab"}, Pinned: true})
	entry := mustApply(a, create)
	offline := pull(b, homeScope, 0)
	if len(offline.Entries) != 2 || offline.Cursor != entry.Version {
		t.Fatalf("initial snapshot %+v", offline)
	}
	aValue, bValue := entry.Value, entry.Value
	aValue.Alias, bValue.Alias = "A edit", "B edit"
	bValue.Tags = []string{"mobile"}
	offlineNetwork.Store(true)
	if scope(b) != homeScope {
		t.Fatal("offline scope lost its account identity")
	}
	loser := makeRequest(personal, entry.Version, &bValue)
	call(b, "account.addressBook.write", loser, "network", nil)
	updated := mustApply(a, makeRequest(personal, entry.Version, &aValue))
	offlineNetwork.Store(false)
	conflict := write(b, loser).Conflict
	if conflict == nil || !reflect.DeepEqual(conflict.Current, updated) || !reflect.DeepEqual(conflict.Proposed, loser) {
		t.Fatalf("did not preserve both revisions: %+v", conflict)
	}
	merged := conflict.Current.Value
	merged.Tags = append(append([]string(nil), merged.Tags...), conflict.Proposed.Value.Tags...)
	result := mustApply(b, makeRequest(personal, conflict.Current.Version, &merged))
	if result.Value.Alias != "A edit" || !reflect.DeepEqual(result.Value.Tags, []string{"lab", "mobile"}) {
		t.Fatalf("merge = %+v", result)
	}
	if replay := mustApply(b, create); !reflect.DeepEqual(replay, entry) {
		t.Fatalf("historical retry changed its receipt: %+v", replay)
	}
	tombstone := mustApply(a, makeRequest(group, createdGroup.Version, nil))
	staleRename := makeRequest(group, createdGroup.Version, &wire.AddressBookFields{Name: "Recovered"})
	groupConflict := write(b, staleRename).Conflict
	if groupConflict == nil || !groupConflict.Current.Deleted || groupConflict.Proposed.Value.Name != "Recovered" {
		t.Fatalf("expected a tombstone and the proposed rename, got %+v", groupConflict)
	}
	page := pull(b, homeScope, offline.Cursor)
	if len(page.Entries) != 2 || !reflect.DeepEqual(page.Entries[0], result) || !reflect.DeepEqual(page.Entries[1], tombstone) {
		t.Fatalf("offline delta = %+v", page)
	}
	restored := mustApply(b, makeRequest(group, groupConflict.Current.Version, groupConflict.Proposed.Value))
	full := pull(a, homeScope, 0)
	if len(full.Entries) != 2 || !reflect.DeepEqual(full.Entries[0], result) || !reflect.DeepEqual(full.Entries[1], restored) ||
		restored.Deleted || restored.Value.Name != "Recovered" {
		t.Fatalf("full rebuild after restore = %+v", full)
	}
	// The Windows/Android directory adapter shares the same wire book as Apple.
	type clientBook struct {
		Token   string                           `json:"token"`
		Entries map[string]wire.AddressBookEntry `json:"entries"`
		Drafts  map[string]struct {
			Conflict *wire.AddressBookEntry `json:"conflict"`
		} `json:"drafts"`
		Issue string `json:"issue"`
	}
	var book clientBook
	sync := func() {
		t.Helper()
		book = clientBook{}
		call(b, "directory.book.sync", map[string]any{"epoch": mobileState.DirectoryEpoch}, "", &book)
		if book.Issue != "" {
			t.Fatal(book.Issue)
		}
	}
	key := "personal:" + personal.ID
	sync()
	if !reflect.DeepEqual(book.Entries[key], result) || book.Entries["group:"+group.ID].Value.Name != "Recovered" {
		t.Fatalf("native directory did not load Apple's metadata: %+v", book)
	}
	edit := func(entry wire.AddressBookEntry, value *wire.AddressBookFields, resolution string) {
		t.Helper()
		call(b, "directory.book.edit", map[string]any{"epoch": mobileState.DirectoryEpoch, "token": book.Token,
			"ref": personal, "baseVersion": entry.Version, "base": entry.Value, "value": value, "resolve": resolution}, "", nil)
	}
	offlineNetwork.Store(true)
	nativeValue := result.Value
	nativeValue.Alias = "Android rename"
	edit(result, &nativeValue, "")
	appleValue := result.Value
	appleValue.Tags = []string{"new Apple tag"}
	appleEdit := mustApply(a, makeRequest(personal, result.Version, &appleValue))
	offlineNetwork.Store(false)
	sync()
	if received := book.Drafts[key].Conflict; received == nil || !reflect.DeepEqual(*received, appleEdit) {
		t.Fatalf("native directory omitted Apple's conflicting write: %+v", book)
	}
	edit(appleEdit, nil, "merge")
	sync()
	if got := book.Entries[key]; got.Value.Alias != nativeValue.Alias || !reflect.DeepEqual(got.Value.Tags, appleValue.Tags) {
		t.Fatalf("native merge = %+v", got)
	}
	var windowsBook clientBook
	call(windows, "directory.book.sync", map[string]any{"epoch": windowsState.DirectoryEpoch}, "", &windowsBook)
	windowsEntry := windowsBook.Entries[key]
	if windowsEntry.Value.Alias != nativeValue.Alias {
		t.Fatalf("Windows did not read the Android edit: %+v", windowsBook)
	}
	windowsValue := windowsEntry.Value
	windowsValue.Alias = "Windows rename"
	call(windows, "directory.book.edit", map[string]any{"epoch": windowsState.DirectoryEpoch, "token": windowsBook.Token,
		"ref": personal, "baseVersion": windowsEntry.Version, "base": windowsEntry.Value, "value": windowsValue}, "", nil)
	call(windows, "directory.book.sync", map[string]any{"epoch": windowsState.DirectoryEpoch}, "", nil)
	iphonePage := pull(iphone, homeScope, windowsEntry.Version)
	if len(iphonePage.Entries) != 1 || iphonePage.Entries[0].Value.Alias != windowsValue.Alias {
		t.Fatalf("iOS did not read the Windows alias: %+v", iphonePage)
	}
	mustApply(iphone, makeRequest(personal, iphonePage.Cursor, nil))
	sync()
	if !book.Entries[key].Deleted {
		t.Fatalf("Android did not observe iOS clearing the alias: %+v", book)
	}
	if page := pull(a, homeScope, restored.Version); len(page.Entries) != 1 || !page.Entries[0].Deleted {
		t.Fatalf("macOS did not receive the iOS deletion: %+v", page)
	}
	head := book.Entries[key].Version
	previousToken, previousEpoch := book.Token, mobileState.DirectoryEpoch
	call(b, "account.logout", struct{}{}, "", nil)
	mobileState = login(b, home)
	call(b, "directory.book.edit", map[string]any{"epoch": previousEpoch, "token": previousToken,
		"ref": personal, "baseVersion": head, "value": nativeValue}, "not_logged_in", nil)
	sync()
	if book.Token == previousToken || !book.Entries[key].Deleted {
		t.Fatalf("same-account relogin did not retire previous view identity: %+v", book)
	}
	otherReq := makeRequest(wire.DeviceReference{Kind: "personal", ID: otherState.Device.UUID}, 0, &wire.AddressBookFields{Alias: "Other"})
	otherReq.Scope, otherReq.MutationID = otherScope, create.MutationID
	otherEntry := mustApply(c, otherReq)
	call(c, "account.addressBook.pull", wire.AddressBookPullRequest{Scope: homeScope}, "invalid", nil)
	call(a, "account.logout", struct{}{}, "", nil)
	call(a, "account.addressBook.pull", wire.AddressBookPullRequest{Scope: homeScope}, "not_logged_in", nil)
	login(a, other)
	call(a, "account.addressBook.write", loser, "invalid", nil)
	if page := pull(a, otherScope, 0); len(page.Entries) != 1 || !reflect.DeepEqual(page.Entries[0], otherEntry) {
		t.Fatalf("account switch leaked another book: %+v", page)
	}
	if page := pull(b, homeScope, head); len(page.Entries) != 0 || page.Cursor != head {
		t.Fatalf("logout and retry should leave home unchanged: %+v", page)
	}
}
