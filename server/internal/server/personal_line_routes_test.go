package server

import (
	"net/http"
	"reflect"
	"slices"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/config"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/testclient"
)

func createPersonalLineForDeviceTest(t *testing.T, f *fixture, account string, input lines.PersonalInput) lines.PersonalLine {
	t.Helper()
	if err := f.service.Lines.PutPersonal(t.Context(), auth.Actor{AccountID: account}, input); err != nil {
		t.Fatal(err)
	}
	owned, err := f.service.Lines.ListPersonal(t.Context(), account)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range owned.Lines {
		if item.Kind == input.Kind {
			return item
		}
	}
	t.Fatal("created personal line was not listed")
	return lines.PersonalLine{}
}

func personalLineInReply(t *testing.T, client *testclient.Client, id string) wire.Line {
	t.Helper()
	list := signed[wire.LinesResponse](t, client, http.MethodGet, "/lines", nil, http.StatusOK)
	for _, item := range list.Lines {
		if item.ID == id {
			return item
		}
	}
	t.Fatal("signed list did not return the expected line")
	return wire.Line{}
}

func TestSignedPersonalEnrollmentResolvesOwnershipBeforeStableRateLimit(t *testing.T) {
	f := newFixture(t, false)
	f.update(func(settings *config.Settings) {
		settings.PersonalLines = true
		settings.Limits.Enrollment.Count = 1
	})
	owner, foreign := f.create("personal-route-owner"), f.create("personal-route-foreign")
	player := f.device()
	f.logIn(player, owner.Username)
	headInput := lines.PersonalInput{Kind: lines.PersonalHeadscale, Name: "Test HTTPS Headscale",
		ControlURL: "https://headscale.example.test", Enrollment: "interactive"}
	tailInput := lines.PersonalInput{Kind: lines.PersonalTailscale, Name: "Test official Tailscale", Enrollment: "interactive"}
	head := createPersonalLineForDeviceTest(t, f, owner.ID, headInput)
	tail := createPersonalLineForDeviceTest(t, f, owner.ID, tailInput)
	foreignHead := createPersonalLineForDeviceTest(t, f, foreign.ID, headInput)

	if _, err := f.db.ExecContext(t.Context(), "UPDATE accounts SET perms_json=? WHERE id=?", `{"platformNetwork":false}`, owner.ID); err != nil {
		t.Fatal(err)
	}
	list := signed[wire.LinesResponse](t, player, http.MethodGet, "/lines", nil, http.StatusOK)
	platform := slices.IndexFunc(list.Lines, func(item wire.Line) bool { return item.ID == lines.Platform })
	if len(list.Lines) != 3 || platform < 0 || list.Lines[platform].Available ||
		slices.ContainsFunc(list.Lines, func(item wire.Line) bool { return item.ID == foreignHead.ID }) {
		t.Fatal("signed list did not isolate owner lines or preserve the disabled public line")
	}
	for _, item := range list.Lines {
		if item.ID != lines.Platform && (!item.Available || item.Priority != 10 || item.CredentialExpiresAt != nil) {
			t.Fatal("enabled interactive personal line had incorrect signed metadata")
		}
	}

	path := func(id string) string { return "/lines/" + id + "/enroll" }
	outside := fail(t, player, http.MethodPost, path(foreignHead.ID), wire.EmptyRequest{}, wire.CodeNotFound)
	unknown := fail(t, player, http.MethodPost, path("ln_unknown99999"), wire.EmptyRequest{}, wire.CodeNotFound)
	if !reflect.DeepEqual(outside, unknown) {
		t.Fatal("signed enrollment distinguished foreign and unknown line IDs")
	}
	enroll := func(id string) {
		t.Helper()
		result := signed[wire.LineEnrollResponse](t, player, http.MethodPost, path(id), wire.EmptyRequest{}, http.StatusOK)
		if result != (wire.LineEnrollResponse{Mode: "interactive"}) {
			t.Fatal("interactive line returned credential fields")
		}
	}
	enroll(head.ID)
	fail(t, player, http.MethodPost, path(head.ID), wire.EmptyRequest{}, wire.CodeRateLimited)
	enroll(tail.ID)

	if err := f.service.Lines.DeletePersonal(t.Context(), auth.Actor{AccountID: owner.ID}, head.ID); err != nil {
		t.Fatal(err)
	}
	recreated := createPersonalLineForDeviceTest(t, f, owner.ID, headInput)
	if recreated.ID == head.ID {
		t.Fatal("recreated test line reused its removed ID")
	}
	fail(t, player, http.MethodPost, path(recreated.ID), wire.EmptyRequest{}, wire.CodeRateLimited)
}

func TestSignedPersonalNodeProjectionGatesOwnerAndAvailability(t *testing.T) {
	f := newFixture(t, false)
	f.update(func(settings *config.Settings) { settings.PersonalLines = true })
	owner, foreign := f.create("personal-directory-owner"), f.create("personal-directory-foreign")
	viewer, host, outsider := f.device(), f.device(), f.device()
	f.logIn(viewer, owner.Username)
	f.logIn(host, owner.Username)
	f.logIn(outsider, foreign.Username)
	const code = "synthetic-signed-personal-key"
	expiry := f.clock().Unix() + 15
	input := lines.PersonalInput{Kind: lines.PersonalHeadscale, Name: "Test personal node", ControlURL: "https://headscale.example.test",
		Enrollment: "shared_key", SharedKey: code, CredentialExpiresAt: &expiry}
	personal := createPersonalLineForDeviceTest(t, f, owner.ID, input)
	outsideLine := createPersonalLineForDeviceTest(t, f, foreign.ID, input)
	lineMetadata := personalLineInReply(t, viewer, personal.ID)
	if lineMetadata.CredentialExpiresAt == nil || *lineMetadata.CredentialExpiresAt != expiry {
		t.Fatal("signed list did not return the shared credential expiry")
	}

	const instanceID = "personal-directory-fixture"
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := f.db.ExecContext(t.Context(), query, args...); err != nil {
			t.Fatal(err)
		}
	}
	exec(`INSERT INTO hs_instances(id,name,control_url,api_key,max_accounts,max_nodes)
		VALUES (?,'Synthetic public directory fixture','https://public.example.test',X'00',8,8)`, instanceID)
	exec(`INSERT INTO account_hs(account_id,instance_id,hs_user_id,hs_user_name)
		VALUES (?,?,'1','qd-directory-fixture')`, owner.ID, instanceID)
	exec(`INSERT INTO device_nodes(device_uuid,line_id,account_id,hs_instance_id,ip,hostname,verified,updated_at)
		VALUES (?,?,?,?,?,?,1,?)`, host.Device.UUID, lines.Platform, owner.ID, instanceID, "100.64.0.19", "fixture", f.clock().Unix())
	exec(`INSERT INTO device_nodes(device_uuid,line_id,account_id,ip,hostname,verified,updated_at)
		VALUES (?,?,?,?,?,0,?)`, host.Device.UUID, outsideLine.ID, owner.ID, "100.64.8.9", "stale-foreign", f.clock().Unix())

	presence := wire.PresenceRequest{Sharing: true, Port: 5908, AppVersion: "0.8.0", Caps: []string{"host"},
		Lines: []wire.PresenceLine{
			{Line: personal.ID, IP: "100.64.8.8", State: "running"},
			{Line: outsideLine.ID, IP: "100.64.8.10", State: "running"},
		}}
	signed[wire.PresenceResponse](t, host, http.MethodPost, "/presence", presence, http.StatusOK)
	base := wire.DirectoryLine{Line: lines.Platform, IP: "100.64.0.19"}
	canonical := wire.DirectoryLine{Line: personal.ID, IP: "100.64.8.5"}
	expectLines := func(want []wire.DirectoryLine) int64 {
		t.Helper()
		current := signed[wire.DirectoryResponse](t, viewer, http.MethodGet, "/devices", nil, http.StatusOK)
		device := directoryMember(t, current, host.Device.UUID)
		if !slices.Equal(device.Lines, want) {
			t.Fatalf("directory lines = %v, want %v", device.Lines, want)
		}
		return current.Rev
	}
	before := expectLines([]wire.DirectoryLine{base})
	path := "/lines/" + personal.ID + "/node"
	report := wire.LineNodeRequest{IP: "::ffff:100.64.8.5", Hostname: "synthetic-node"}
	fail(t, outsider, http.MethodPost, path, report, wire.CodeNotFound)
	fail(t, host, http.MethodPost, path, wire.LineNodeRequest{IP: "127.0.0.1", Hostname: report.Hostname}, wire.CodeBadRequest)
	result := signed[wire.LineNodeResponse](t, host, http.MethodPost, path, report, http.StatusOK)
	if !result.OK || result.Verified {
		t.Fatal("personal node report was not saved as unverified")
	}
	current := expectLines([]wire.DirectoryLine{canonical, base})
	report.IP = canonical.IP
	signed[wire.LineNodeResponse](t, host, http.MethodPost, path, report, http.StatusOK)
	if current != before+1 || expectLines([]wire.DirectoryLine{canonical, base}) != current {
		t.Fatal("only the changed canonical report should advance directory revision")
	}
	other := signed[wire.DirectoryResponse](t, outsider, http.MethodGet, "/devices", nil, http.StatusOK)
	if len(other.Devices) != 1 || other.Devices[0].UUID != outsider.Device.UUID || len(other.Devices[0].Lines) > 0 {
		t.Fatal("another account could view the reported addresses")
	}

	f.update(func(settings *config.Settings) { settings.PersonalLines = false })
	expectLines([]wire.DirectoryLine{base})
	fail(t, host, http.MethodPost, path, report, wire.CodeLineUnavailable)
	f.update(func(settings *config.Settings) { settings.PersonalLines = true })

	exec("UPDATE accounts SET perms_json=? WHERE id=?", `{"personalLines":false}`, owner.ID)
	expectLines([]wire.DirectoryLine{base})
	fail(t, host, http.MethodPost, path, report, wire.CodeLineUnavailable)
	exec("UPDATE accounts SET perms_json=? WHERE id=?", "{}", owner.ID)

	webActor := auth.Actor{AccountID: owner.ID}
	if err := f.service.Lines.SetPersonalEnabled(t.Context(), webActor, personal.ID, false); err != nil {
		t.Fatal(err)
	}
	expectLines([]wire.DirectoryLine{base})
	if err := f.service.Lines.SetPersonalEnabled(t.Context(), webActor, personal.ID, true); err != nil {
		t.Fatal(err)
	}
	signed[wire.LineNodeResponse](t, host, http.MethodPost, path, report, http.StatusOK)
	expectLines([]wire.DirectoryLine{canonical, base})

	f.now.Store(expiry)
	expectLines([]wire.DirectoryLine{base})
	fail(t, host, http.MethodPost, path, report, wire.CodeLineUnavailable)
	if err := f.service.Lines.DeletePersonal(t.Context(), webActor, personal.ID); err != nil {
		t.Fatal(err)
	}
	fail(t, host, http.MethodPost, path, report, wire.CodeNotFound)
	f.now.Add(90)
	expectLines(nil)
	f.assertLogSafe(code)
}
