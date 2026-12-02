package server

import (
	"encoding/csv"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"quietdesk/account/wire"
	"quietdesk/server/internal/auth"
	"quietdesk/server/internal/organizations"
)

type organizationFlushRecorder struct {
	*httptest.ResponseRecorder
	afterFlush func()
}

func (w *organizationFlushRecorder) Flush() {
	w.ResponseRecorder.Flush()
	if w.afterFlush != nil {
		w.afterFlush()
		w.afterFlush = nil
	}
}

func TestOrganizationActivityWebAndScopedAPI(t *testing.T) {
	f := newFixture(t, false)
	account, host := organizationFixtureAccount(t, f, "activity-owner", "user")
	_, outsider := organizationFixtureAccount(t, f, "activity-outsider", "admin")
	org := organizationCreate(t, host, "Activity fixture")
	other := organizationCreate(t, outsider, "Other tenant")
	code, _ := organizationInvite(t, host, org)
	browser := newBrowser(f)
	browser.login("activity-owner", syntheticPass, "")
	path := "/me/organizations/" + org + "/activity"
	api := wire.APIPrefix + "/organizations/" + org + "/audit"
	browser.get("/me/organizations/"+other+"/activity", http.StatusNotFound)

	issue := func(scope string) string {
		form := organizationForm(t, browser.get(path, http.StatusOK).body, "issue")
		form.Set("hours", "1")
		form.Set("scope", scope)
		body := browser.post(path, form, http.StatusOK).body
		match := regexp.MustCompile(`readonly value="([A-Za-z0-9_-]{43})"`).FindStringSubmatch(body)
		if len(match) != 2 || strings.Contains(browser.get(path, http.StatusOK).body, match[1]) {
			t.Fatal("management secret should appear only on the issue response")
		}
		return match[1]
	}

	readToken := issue(organizations.AuditRead)
	exportToken := issue(organizations.AuditExport)
	request := func(path, token string, response http.ResponseWriter) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, f.test.URL+path, nil).WithContext(t.Context())
		req.Header.Set("Authorization", "Bearer "+token)
		f.test.Config.Handler.ServeHTTP(response, req)
	}
	read := func(path, token string, status int) *httptest.ResponseRecorder {
		t.Helper()
		out := httptest.NewRecorder()
		request(path, token, out)
		if out.Code != status {
			t.Fatalf("GET %s: %d, expected %d", path, out.Code, status)
		}
		return out
	}

	// A read snapshot must remain available while another connection owns the SQLite writer lock.
	writer, err := f.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer writer.Rollback()
	read(api, readToken, http.StatusOK)
	if err := writer.Rollback(); err != nil {
		t.Fatal(err)
	}

	var first, second organizations.AuditPage
	if err := json.Unmarshal(read(api+"?limit=1", readToken, http.StatusOK).Body.Bytes(), &first); err != nil || len(first.Records) != 1 || first.Next == 0 {
		t.Fatalf("first page did not have a continuation: %v", err)
	}
	cursor := strconv.FormatInt(first.Next, 10)
	if err := json.Unmarshal(read(api+"?limit=1&before="+cursor, readToken, http.StatusOK).Body.Bytes(), &second); err != nil ||
		len(second.Records) != 1 || second.Records[0].ID >= first.Records[0].ID {
		t.Fatalf("continuation overlapped or skipped the page: %v", err)
	}
	read(api+"?from=1&until=9999999999", readToken, http.StatusBadRequest)
	read(api+"?limit=101", readToken, http.StatusBadRequest)
	read(api+"/export", readToken, http.StatusForbidden)
	read(api, exportToken, http.StatusForbidden)
	read(wire.APIPrefix+"/organizations/"+other+"/audit", readToken, http.StatusForbidden)
	now := f.now.Load()
	timeRange := "?from=" + strconv.FormatInt(now-30, 10) + "&until=" + strconv.FormatInt(now, 10)
	var excluded organizations.AuditPage
	if err := json.Unmarshal(read(api+timeRange, readToken, http.StatusOK).Body.Bytes(), &excluded); err != nil || len(excluded.Records) != 0 {
		t.Fatal("exclusive upper time bound returned rows", err)
	}
	limited := read(api+"/export?limit=1", exportToken, http.StatusOK)
	if limited.Result().Trailer.Get("X-QuietDesk-Export-Status") != "page-limit" ||
		limited.Result().Trailer.Get("X-QuietDesk-Next") != cursor {
		t.Fatal("export page limit did not provide its continuation")
	}

	// Seed a spreadsheet-sensitive target while keeping all public writers on typed identifiers.
	if _, err := f.db.Exec(`UPDATE audit SET organization_resource='  =1+1' WHERE id=?`, first.Records[0].ID); err != nil {
		t.Fatal(err)
	}
	complete := read(api+"/export", exportToken, http.StatusOK)
	rows, err := csv.NewReader(complete.Body).ReadAll()
	if err != nil || len(rows) != 5 || rows[1][4] != "'  =1+1" ||
		complete.Result().Trailer.Get("X-QuietDesk-Export-Status") != "complete" {
		t.Fatalf("expected complete escaped CSV, got %d rows, %v", len(rows), err)
	}
	exportDigest, _ := auth.TokenDigest(exportToken)
	var exportID string
	if err := f.db.QueryRow("SELECT id FROM organization_management_tokens WHERE token_hash=?", exportDigest).Scan(&exportID); err != nil {
		t.Fatal(err)
	}
	actor := auth.Actor{AccountID: account.ID}
	out := &organizationFlushRecorder{ResponseRecorder: httptest.NewRecorder(), afterFlush: func() {
		if err := f.service.Organizations.RevokeManagementToken(t.Context(), actor, org, exportID); err != nil {
			t.Fatal(err)
		}
	}}
	request(api+"/export", exportToken, out)
	rows, err = csv.NewReader(out.Body).ReadAll()
	if err != nil || len(rows) != 2 || out.Result().Trailer.Get("X-QuietDesk-Export-Status") != "interrupted" {
		t.Fatalf("revoked in-flight export kept writing: %d rows, %v", len(rows), err)
	}
	read(api+"/export", exportToken, http.StatusForbidden)
	for range 9 {
		if _, err := f.service.Organizations.IssueManagementToken(t.Context(), actor, org, organizations.AuditRead, 1); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.service.Organizations.IssueManagementToken(t.Context(), actor, org, organizations.AuditRead, 1); err == nil {
		t.Fatal("active token quota was not enforced")
	}
	f.now.Add(3600)
	read(api, readToken, http.StatusForbidden)

	var leaked int
	if err := f.db.QueryRow(`SELECT count(*) FROM audit WHERE organization_id=? AND
		(instr(detail_json,?)>0 OR instr(detail_json,?)>0)`, org, code, readToken).Scan(&leaked); err != nil || leaked != 0 {
		t.Fatal("audit retained secret material", err)
	}
	f.assertLogSafe(readToken, exportToken, code)
}
