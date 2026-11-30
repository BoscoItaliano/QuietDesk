package server

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"quietdesk/account/wire"
)

func TestOwnRelayConfigsOnWebAndSignedDevices(t *testing.T) {
	f := newFixture(t, false)
	admin := phaseBrowser(f, phaseAccount(t, f, "relay-config-admin", "superadmin"))
	ownerAccount := phaseAccount(t, f, "relay-config-owner", "user")
	foreignAccount := phaseAccount(t, f, "relay-config-foreign", "user")
	owner, foreign := phaseBrowser(f, ownerAccount), phaseBrowser(f, foreignAccount)
	viewer, outsider := f.device(), f.device()
	f.logIn(viewer, ownerAccount.Username)
	f.logIn(outsider, foreignAccount.Username)
	features := sessionFeatures(t, f)
	if !features.RelayConfigs || features.PersonalLines {
		t.Fatal("relay sync capability must be independent of the default personal network setting")
	}

	const get = "/relay-configs"
	const name = "合成中继"
	key, pin := strings.Repeat("ab", 32), strings.Repeat("54", 32)
	form := url.Values{
		"action": {"save-relay"}, "name": {name}, "address": {"Relay.Example.test"},
		"accessKey": {key}, "certSHA256": {pin},
	}
	unsigned, err := f.test.Client().Get(f.test.URL + wire.APIPrefix + get)
	if err != nil {
		t.Fatal(err)
	}
	_ = decodeResponse[wire.ErrorResponse](t, unsigned, http.StatusUnauthorized)
	owner.post(personalLinesPagePath, form, http.StatusForbidden)
	if result := signed[wire.RelayConfigsResponse](t, viewer, http.MethodGet, get, nil, http.StatusOK); !result.Valid() || len(result.Nodes) != 0 {
		t.Fatal("CSRF-rejected request changed relay configs")
	}

	cursor := currentCursor(t, viewer)
	save := phaseRequest(owner, personalLinesPagePath, form, http.StatusSeeOther)
	response, err := viewer.Do(t.Context(), http.MethodGet, wire.APIPrefix+get, nil)
	if err != nil {
		t.Fatal(err)
	}
	if response.Header.Get("Cache-Control") != "no-store" {
		t.Error("signed response containing access keys can be cached")
	}
	created := decodeResponse[wire.RelayConfigsResponse](t, response, http.StatusOK)
	if !created.Valid() || len(created.Nodes) != 1 || save.header.Get("Location") != personalLinesPagePath {
		t.Fatal("valid signed owner relay config was not returned")
	}
	changes := signed[wire.EventsResponse](t, viewer, http.MethodGet, eventPath(cursor, 0), nil, http.StatusOK)
	var revision wire.RevisionEvent
	if len(changes.Events) != 1 || changes.Events[0].Type != wire.EventLinesChanged ||
		json.Unmarshal(changes.Events[0].Data, &revision) != nil || revision.Rev != created.Rev ||
		bytes.Contains(changes.Events[0].Data, []byte(key)) {
		t.Fatal("device did not receive a revision-only notification about the committed relay change")
	}
	node := created.Nodes[0]
	if node.Name != name || node.Address != "tls://relay.example.test:443" || node.AccessKey != key || node.CertSHA256 != pin {
		t.Fatal("owner response did not preserve normalized metadata and access key")
	}
	if outside := signed[wire.RelayConfigsResponse](t, outsider, http.MethodGet, get, nil, http.StatusOK); !outside.Valid() || len(outside.Nodes) != 0 {
		t.Fatal("another account received a relay config")
	}
	id := node.ID
	edit := personalLinesPagePath + "?relay=" + url.QueryEscape(id)
	for _, path := range []string{personalLinesPagePath, edit} {
		page := owner.get(path, http.StatusOK)
		if !strings.Contains(page.body, name) || strings.Contains(page.body, key) || page.header.Get("Cache-Control") != "no-store" {
			t.Fatal("account page missed its relay, revealed its relay key, or allowed caching")
		}
	}
	foreign.get(edit, http.StatusNotFound)
	phaseRequest(foreign, personalLinesPagePath, url.Values{"action": {"delete-relay"}, "id": {id}}, http.StatusNotFound)

	var encrypted []byte
	if err := f.db.QueryRow("SELECT access_key FROM account_relay_configs WHERE id=?", id).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	rawKey, _ := hex.DecodeString(key)
	if len(encrypted) <= len(rawKey) || bytes.Contains(encrypted, rawKey) || bytes.Contains(encrypted, []byte(key)) {
		t.Fatal("the database did not store an encrypted relay access key")
	}

	form.Set("id", id)
	form.Set("name", "更新的中继")
	form.Set("certSHA256", ":")
	invalid := phaseRequest(owner, personalLinesPagePath, form, http.StatusBadRequest)
	if strings.Contains(invalid.body, key) {
		t.Fatal("invalid form echoed its relay key")
	}
	form.Set("certSHA256", "")
	form.Del("accessKey")
	form.Set("address", "other.example.test")
	phaseRequest(owner, personalLinesPagePath, form, http.StatusBadRequest)
	form.Set("address", "tls://relay.example.test:443")
	phaseRequest(owner, personalLinesPagePath, form, http.StatusSeeOther)
	edited := signed[wire.RelayConfigsResponse](t, viewer, http.MethodGet, get, nil, http.StatusOK)
	if !edited.Valid() || len(edited.Nodes) != 1 || edited.Rev <= created.Rev || edited.Nodes[0].ID != id ||
		edited.Nodes[0].Name != "更新的中继" || edited.Nodes[0].AccessKey != key || edited.Nodes[0].CertSHA256 != "" {
		t.Fatal("relay metadata update lost the saved key, identity or system-trust selection")
	}

	var before, after, directoryEvents int
	count := func(account string, kind wire.EventType, out *int) {
		t.Helper()
		if err := f.db.QueryRow("SELECT COUNT(*) FROM events WHERE account_id=? AND type=?", account, kind).Scan(out); err != nil {
			t.Fatal(err)
		}
	}
	count(ownerAccount.ID, wire.EventLinesChanged, &before)
	if before < 2 {
		t.Fatal("relay create and edit did not publish lines.changed")
	}
	count(ownerAccount.ID, wire.EventDirectoryChanged, &directoryEvents)
	changePermission := func(account string, allow bool) {
		t.Helper()
		values := url.Values{"action": {"details"}, "role": {"user"}, "maxDevices": {"10"}, "platformNetwork": {"on"},
			"idConnectIn": {"on"}, "idConnectOut": {"on"}}
		if allow {
			values.Set("personalLines", "on")
		}
		phaseRequest(admin, "/admin/accounts/"+url.PathEscape(account), values, http.StatusSeeOther)
	}
	changePermission(ownerAccount.ID, false)
	count(ownerAccount.ID, wire.EventLinesChanged, &after)
	if after != before+1 {
		t.Fatal("relay-only account did not receive the permission-change event")
	}
	count(ownerAccount.ID, wire.EventDirectoryChanged, &after)
	if after != directoryEvents {
		t.Fatal("relay-only permission change affected the device directory")
	}
	denied := signed[wire.RelayConfigsResponse](t, viewer, http.MethodGet, get, nil, http.StatusOK)
	if !denied.Valid() || len(denied.Nodes) != 0 || denied.Rev <= edited.Rev {
		t.Fatal("permission change did not hide the configured relay from signed devices")
	}
	owner.get(edit, http.StatusForbidden)
	phaseRequest(owner, personalLinesPagePath, form, http.StatusForbidden)
	changePermission(foreignAccount.ID, false)
	count(foreignAccount.ID, wire.EventLinesChanged, &after)
	if after != 0 {
		t.Fatal("permission update notified an account without personal configs")
	}
	changePermission(ownerAccount.ID, true)
	reenabled := signed[wire.RelayConfigsResponse](t, viewer, http.MethodGet, get, nil, http.StatusOK)
	if !reenabled.Valid() || len(reenabled.Nodes) != 1 || reenabled.Nodes[0] != edited.Nodes[0] {
		t.Fatal("permission reenable did not restore the same node")
	}

	phaseRequest(owner, personalLinesPagePath, url.Values{"action": {"delete-relay"}, "id": {id}}, http.StatusSeeOther)
	deleted := signed[wire.RelayConfigsResponse](t, viewer, http.MethodGet, get, nil, http.StatusOK)
	if !deleted.Valid() || len(deleted.Nodes) != 0 || deleted.Rev <= reenabled.Rev {
		t.Fatal("delete did not advance the signed relay list")
	}
	var auditSecrets int
	if err := f.db.QueryRow("SELECT COUNT(*) FROM audit WHERE instr(detail_json, ?) > 0", key).Scan(&auditSecrets); err != nil {
		t.Fatal(err)
	}
	if auditSecrets != 0 || strings.Contains(f.logs.output(), key) {
		t.Fatal("relay access key appeared in audit data or server logs")
	}
}

func TestWebRelayConfigLimitBelongsToAccount(t *testing.T) {
	f := newFixture(t, false)
	ownerAccount := phaseAccount(t, f, "relay-cap-owner", "user")
	owner := phaseBrowser(f, ownerAccount)
	foreign := phaseBrowser(f, phaseAccount(t, f, "relay-cap-foreign", "user"))
	form := url.Values{
		"action": {"save-relay"}, "name": {"合成节点"}, "accessKey": {strings.Repeat("75", 32)},
	}
	for i := range wire.MaxRelayConfigs {
		form.Set("address", "relay"+strconv.Itoa(i)+".example.test:7443")
		phaseRequest(owner, personalLinesPagePath, form, http.StatusSeeOther)
	}
	owner.get(personalLinesPagePath+"?relay=new", http.StatusBadRequest)
	form.Set("address", "relay-extra.example.test")
	phaseRequest(owner, personalLinesPagePath, form, http.StatusBadRequest)
	phaseRequest(foreign, personalLinesPagePath, form, http.StatusSeeOther)
	list, err := f.service.Lines.ListRelayConfigMetadata(t.Context(), ownerAccount.ID)
	if err != nil || len(list.Nodes) != wire.MaxRelayConfigs {
		t.Fatal("node cap left unexpected owner state")
	}
}
