package server

import (
	"net/http"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/lines"
	"quietdesk/server/internal/testheadscale"
)

func TestSignedLineRoutesIssueKeyAndApplyEnrollmentLimit(t *testing.T) {
	f := newFixture(t, false)
	head := testheadscale.New()
	t.Cleanup(head.Close)
	_, err := f.service.Lines.UpsertInstance(t.Context(), lines.InstanceConfig{Instance: lines.Instance{
		Name: "Fixture", ControlURL: head.URL, MaxAccounts: 8, MaxNodes: 8, Enabled: true},
		APIKey: testheadscale.APIKey}, false)
	if err != nil {
		t.Fatal(err)
	}
	account := f.create("lines-fixture")
	client := f.device()
	f.logIn(client, "lines-fixture")
	info := signed[wire.LinesResponse](t, client, http.MethodGet, "/lines", nil, http.StatusOK)
	if len(info.Lines) != 1 || !info.Lines[0].Available || info.Lines[0].Kind != lines.Platform {
		t.Fatal("signed caller did not receive public network candidate")
	}
	granted := signed[wire.LineEnrollResponse](t, client, http.MethodPost, "/lines/platform/enroll", wire.EmptyRequest{}, http.StatusOK)
	if granted.AuthKey == "" || granted.Mode != "authKey" {
		t.Fatal("signed enrollment returned no key")
	}
	for i := 0; i < 11; i++ {
		signed[wire.LineEnrollResponse](t, client, http.MethodPost, "/lines/platform/enroll", wire.EmptyRequest{}, http.StatusOK)
	}
	fail(t, client, http.MethodPost, "/lines/platform/enroll", wire.EmptyRequest{}, wire.CodeRateLimited)
	f.assertLogSafe(granted.AuthKey, testheadscale.APIKey)
	if _, err := f.db.ExecContext(t.Context(), "UPDATE accounts SET perms_json=? WHERE id=?",
		`{"platformNetwork":false}`, account.ID); err != nil {
		t.Fatal(err)
	}
	info = signed[wire.LinesResponse](t, client, http.MethodGet, "/lines", nil, http.StatusOK)
	if info.Lines[0].Available || info.Lines[0].Reason != "disabled" || info.Lines[0].ControlURL != "" {
		t.Fatal("disabled account received public network access")
	}
}
