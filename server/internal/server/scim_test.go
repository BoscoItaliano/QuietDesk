package server

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/oidclogin"
	"quietdesk/server/internal/scim"
)

func TestSCIMTenantLifecycle(t *testing.T) {
	const org = "aaaaaaaa-aaaa-4aaa-aaaa-aaaaaaaaaaaa"
	const other = "bbbbbbbb-bbbb-4bbb-bbbb-bbbbbbbbbbbb"
	const member = "cccccccc-cccc-4ccc-accc-cccccccccccc"
	const machine = "dddddddd-dddd-4ddd-addd-dddddddddddd"
	const grant = "eeeeeeee-eeee-4eee-aeee-eeeeeeeeeeee"
	const audience = "ffffffff-ffff-4fff-afff-ffffffffffff"
	const viewer = "ffffffff-ffff-4fff-afff-eeeeeeeeeeee"
	const subject = "synthetic-stable-subject"
	const issuer = "https://issuer.example.test"
	token, otherToken := strings.Repeat("a1", 32), strings.Repeat("b2", 32)
	f := newFixtureWithOptions(t, false, func(f *fixture, options *Options) {
		dir := t.TempDir()
		secret := filepath.Join(dir, "secret")
		config := filepath.Join(dir, "provisioning.json")
		if err := os.WriteFile(secret, []byte("synthetic OIDC secret"), 0600); err != nil {
			t.Fatal(err)
		}
		var err error
		options.OIDC, err = oidclogin.New([]oidclogin.Config{
			{ID: "first", Name: "First", Organization: org, Issuer: issuer, ClientID: testClientID, SecretFile: secret},
			{ID: "second", Name: "Second", Organization: other, Issuer: issuer, ClientID: testClientID, SecretFile: secret},
		}, options.PublicURL, nil, f.clock)
		if err != nil {
			t.Fatal(err)
		}
		configJSON := fmt.Sprintf(`[{"organization_id":%q,"oidc_provider":"first","token_sha256":"%x"},
			{"organization_id":%q,"oidc_provider":"second","token_sha256":"%x"}]`,
			org, sha256.Sum256([]byte(token)), other, sha256.Sum256([]byte(otherToken)))
		if err := os.WriteFile(config, []byte(configJSON), 0600); err != nil {
			t.Fatal(err)
		}
		options.SCIM, err = scim.Load(config, options.PublicURL, options.OIDC)
		if err != nil {
			t.Fatal(err)
		}
	})
	root := f.create("scim-local-root")
	tx, err := f.db.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO organizations(id,name,owner_id) VALUES(?1,'First',?3),(?2,'Second',?3);
		INSERT INTO accounts(id,username,display_name,password_hash,created_at,updated_at)
			VALUES(?4,'synthetic-member','Synthetic','unused',1,1);
		INSERT INTO organization_members VALUES(?1,?3,'member'),(?2,?3,'member'),(?1,?4,'member');
		INSERT INTO oidc_links(id,organization_id,account_id,issuer,client_id,subject) VALUES(1,?1,?4,?5,?6,?7);
		INSERT INTO web_sessions(id_hash,account_id,csrf,created_at,last_seen_at,expires_at,ip,user_agent,oidc_link_id)
			VALUES(x'11',?4,'csrf',1,1,unixepoch()+10,'','',1),(x'22',?4,'csrf',1,1,unixepoch()+10,'','',NULL);
		INSERT INTO devices(uuid,account_id,nid,name,platform,os_version,model,app_version,sign_pub,caps_json,created_at)
			VALUES(?10,?3,100000100,'host','macos','','','',x'aa','{}',1),
				(?11,?4,100000101,'viewer','macos','','','',x'bb','{}',1);
		INSERT INTO managed_machines(id,account_id,sign_pub,state,device_uuid) VALUES(?8,?3,x'aaaa','bound',?10);
		INSERT INTO organization_machines(machine_id,organization_id,custodian_id) VALUES(?8,?1,?3);
		INSERT INTO organization_grants(id,token_hash,organization_id,machine_id,audience,subject_account,subject_device,action,revision,machine_version,expires_at,claimed_at)
			VALUES(?9,x'1122',?1,?8,?10,?4,?11,'desktop',
				(SELECT revision FROM organizations WHERE id=?1),1,?12+60,?12);
		INSERT INTO managed_machines(id,account_id,sign_pub,state) VALUES('custody',?4,x'bbbb','bound');
		INSERT INTO organization_machines(machine_id,organization_id,custodian_id) VALUES('custody',?1,?4);
		UPDATE organization_grants SET revision=(SELECT revision FROM organizations WHERE id=?1) WHERE id=?9`,
		org, other, root.ID, member, issuer, testClientID, subject, machine, grant, audience, viewer, f.clock().Unix())
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	type reply struct {
		status int
		body   string
		id     string
		tag    string
		err    error
	}
	send := func(method, path, secret, body, tag string) reply {
		r, err := http.NewRequestWithContext(t.Context(), method, f.test.URL+"/scim/v2/"+path, strings.NewReader(body))
		if err != nil {
			return reply{err: err}
		}
		r.Header.Set("Authorization", "Bearer "+secret)
		r.Header.Set("If-Match", tag)
		response, err := f.test.Client().Do(r)
		if err != nil {
			return reply{err: err}
		}
		defer response.Body.Close()
		raw, err := io.ReadAll(response.Body)
		var data struct{ ID string }
		_ = json.Unmarshal(raw, &data)
		return reply{response.StatusCode, string(raw), data.ID, response.Header.Get("ETag"), err}
	}
	expect := func(status int, r reply) reply {
		t.Helper()
		if r.err != nil || r.status != status {
			t.Fatalf("expected HTTP %d, got %d %s: %v", status, r.status, r.body, r.err)
		}
		return r
	}
	const user = `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"shared@example.test","externalId":"synthetic-stable-subject"}`
	expect(401, send("GET", other+"/Users", token, "", ""))
	results := make(chan reply, 2)
	for range 2 {
		go func() { results <- send("POST", org+"/Users", token, user, "") }()
	}
	first, second := <-results, <-results
	if first.status == 200 {
		first, second = second, first
	}
	expect(201, first)
	expect(200, second)
	if first.id == "" || first.id != second.id {
		t.Fatal("concurrent POST assigned different resources")
	}
	otherUser := expect(201, send("POST", other+"/Users", otherToken, user, ""))
	if otherUser.id == first.id {
		t.Fatal("same userName shared resource IDs across tenants")
	}
	expect(404, send("GET", other+"/Users/"+first.id, otherToken, "", ""))
	lastPage := expect(200, send("GET", org+"/Users?"+url.Values{"filter": {`userName eq "SHARED@EXAMPLE.TEST"`}, "startIndex": {"2"}}.Encode(), token, "", ""))
	if !strings.Contains(lastPage.body, `"totalResults":1`) || !strings.Contains(lastPage.body, `"Resources":[]`) {
		t.Fatal(lastPage.body)
	}
	groupJSON := func(id string) string {
		return fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"Synthetic Group","externalId":"group-subject","members":[{"value":%q}]}`, id)
	}
	expect(400, send("POST", org+"/Groups", token, groupJSON(otherUser.id), ""))
	group := expect(201, send("POST", org+"/Groups", token, groupJSON(first.id), ""))
	remove := fmt.Sprintf(`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"remove","path":%q}]}`,
		fmt.Sprintf(`members[value eq "%s"]`, first.id))
	removed := expect(200, send("PATCH", org+"/Groups/"+group.id, token, remove, group.tag))
	if !strings.Contains(removed.body, `"members":[]`) {
		t.Fatal(removed.body)
	}
	group = expect(200, send("PUT", org+"/Groups/"+group.id, token, groupJSON(first.id), removed.tag))

	host := auth.Actor{DeviceUUID: audience, AccountID: root.ID}
	check := wire.OrganizationGrantCheck{ID: grant, Action: wire.OrganizationDesktopAction}
	if _, err := f.service.Organizations.CheckGrant(t.Context(), host, check); err != nil {
		t.Fatalf("fixture lease did not renew before disable: %v", err)
	}
	const change = `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"replace","path":"active","value":%t}]}`
	path := org + "/Users/" + first.id
	disabled := expect(200, send("PATCH", path, token, fmt.Sprintf(change, false), first.tag))
	expect(412, send("PATCH", path, token, fmt.Sprintf(change, true), first.tag))
	expect(409, send("POST", org+"/Users", token, user, ""))
	expect(200, send("GET", other+"/Users/"+otherUser.id, otherToken, "", ""))
	var membership, machineCount, oidcSessions, localSessions, unrevoked, users int
	err = f.db.QueryRow(`SELECT (SELECT count(*) FROM organization_members WHERE organization_id=? AND account_id=?),
		(SELECT count(*) FROM organization_machines WHERE machine_id='custody'),
		(SELECT count(*) FROM web_sessions WHERE id_hash=x'11'),
		(SELECT count(*) FROM web_sessions WHERE id_hash=x'22'),
		(SELECT count(*) FROM organization_grants WHERE id=? AND revoked_at IS NULL),
		(SELECT count(*) FROM audit WHERE action='organization.scim.users.post' AND organization_id=?)`,
		org, member, grant, org).Scan(&membership, &machineCount, &oidcSessions, &localSessions, &unrevoked, &users)
	if err != nil || membership+machineCount+oidcSessions+unrevoked != 0 || localSessions != 1 || users != 1 {
		t.Fatalf("membership=%d machines=%d OIDC=%d local=%d grants=%d creates=%d: %v", membership, machineCount, oidcSessions, localSessions, unrevoked, users, err)
	}
	_, err = f.service.Organizations.CheckGrant(t.Context(), host, check)
	var failure auth.Failure
	if !errors.As(err, &failure) || failure.Response.Error.Code != wire.CodeDenied {
		t.Fatalf("revoked lease was not denied: %v", err)
	}
	expect(204, send("DELETE", path, token, "", disabled.tag))
	expect(204, send("DELETE", path, token, "", disabled.tag))
	expect(404, send("GET", path, token, "", ""))
	afterDelete := expect(200, send("GET", org+"/Groups/"+group.id, token, "", ""))
	if afterDelete.tag == group.tag || !strings.Contains(afterDelete.body, `"members":[]`) {
		t.Fatal(afterDelete.body)
	}
	emergency := newBrowser(f)
	emergency.login(root.Username, syntheticPass, "")
	emergency.get("/admin", http.StatusOK)

	f.assertLogSafe(token, otherToken, subject, "shared@example.test", "group-subject")
	var auditLeak int
	err = f.db.QueryRow(`SELECT count(*) FROM audit WHERE action LIKE 'organization.scim.%'
		AND (detail_json<>'{}' OR actor_id<>'' OR organization_resource=?)`, subject).Scan(&auditLeak)
	if err != nil || auditLeak != 0 {
		t.Fatalf("audit leaked directory metadata: %d, %v", auditLeak, err)
	}
}
