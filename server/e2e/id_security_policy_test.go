package e2e

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"testing"
	"time"

	"quietdesk/account/kernel"
	"quietdesk/server/internal/accounts"
)

var idPolicyFormCSRF = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

func openPolicyConsole(t *testing.T, f fixture, username string) func(url.Values) {
	t.Helper()
	client := *f.http.Client()
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	cookies := map[string]*http.Cookie{}
	request := func(method, path string, form url.Values, status int) string {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, f.url+path, bytes.NewBufferString(form.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		if method == http.MethodPost {
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status {
			t.Fatalf("policy console %s %s returned HTTP %d, want %d", method, path, res.StatusCode, status)
		}
		for _, cookie := range res.Cookies() {
			if cookie.MaxAge < 0 {
				delete(cookies, cookie.Name)
			} else {
				cookies[cookie.Name] = cookie
			}
		}
		body, err := io.ReadAll(res.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	token := func(page string) string {
		t.Helper()
		match := idPolicyFormCSRF.FindStringSubmatch(page)
		if len(match) != 2 {
			t.Fatal("no CSRF token in policy console")
		}
		return match[1]
	}
	login := token(request(http.MethodGet, "/login", nil, http.StatusOK))
	request(http.MethodPost, "/login", url.Values{"csrf": {login}, "username": {username}, "password": {password}}, http.StatusSeeOther)
	csrf := token(request(http.MethodGet, "/admin/settings", nil, http.StatusOK))
	return func(values url.Values) {
		t.Helper()
		values.Set("action", "id-security-policy")
		values.Set("csrf", csrf)
		request(http.MethodPost, "/admin/settings", values, http.StatusOK)
	}
}

func TestLiveHostSecurityPolicyReachesTwoSignedKernels(t *testing.T) {
	f := runServer(t)
	operator, err := f.service.Accounts.CreateAdmin(t.Context(), accounts.NewAccount{Username: "fixture-host-policy-operator", Password: password})
	if err != nil {
		t.Fatal(err)
	}
	submit := openPolicyConsole(t, f, operator.Username)
	installs := make([]installation, 0, 2)
	for _, username := range []string{"fixture-policy-host-a", "fixture-policy-host-b"} {
		user, err := f.service.Accounts.CreateAccount(t.Context(), accounts.NewAccount{Username: username, Password: password}, "user", "")
		if err != nil {
			t.Fatal(err)
		}
		host := openKernel(t, f.url, username)
		installs = append(installs, host)
		if err := host.LoginPassword(kernel.PasswordLogin{Username: user.Username, Password: password}); err != nil {
			t.Fatal(err)
		}
		waitSnapshot(t, host.Kernel, func(s kernel.Snapshot) bool { return s.Phase == kernel.LoggedIn && s.IDConnect != nil })
		code, rotate, verify := "digits6", "manual", "both"
		if _, err := host.SetIDConnect(kernel.IDConnectPatch{CodeStyle: &code, Rotate: &rotate, Verify: &verify}); err != nil {
			t.Fatal(err)
		}
	}
	started := time.Now()
	submit(url.Values{"idMinCodeStyle": {"alnum8"}, "idMinFixedPassword": {"12"}})
	checkPolicy := func(state kernel.Snapshot, minimum int, restricted bool) bool {
		if state.IDConnect == nil {
			return false
		}
		var status struct {
			MinFixedPassword int               `json:"minFixedPassword"`
			Restrictions     []json.RawMessage `json:"restrictions"`
		}
		data, err := json.Marshal(state.IDConnect)
		if err != nil || json.Unmarshal(data, &status) != nil {
			t.Fatal("invalid kernel policy snapshot")
		}
		return status.MinFixedPassword == minimum && (len(status.Restrictions) > 0) == restricted &&
			state.IDConnect.CodeStyle == "alnum8" && state.IDConnect.Rotate == "afterSession" && state.IDConnect.Verify == "temp"
	}
	for _, host := range installs {
		state := waitSnapshot(t, host.Kernel, func(s kernel.Snapshot) bool { return checkPolicy(s, 12, true) })
		if !hasNotice(state, "idPolicy") {
			t.Fatal("automatic security normalization did not announce the change")
		}
	}
	elapsed := time.Since(started)
	if elapsed > 5*time.Second {
		t.Fatalf("policy did not reach both kernels in five seconds: %s", elapsed)
	}
	t.Logf("both signed kernels enforced the policy in %s", elapsed.Round(time.Millisecond))
	submit(url.Values{"idMinCodeStyle": {"digits6"}, "idMinFixedPassword": {"8"},
		"idAllowManual": {"on"}, "idAllowFixedPassword": {"on"}})
	for _, host := range installs {
		state := waitSnapshot(t, host.Kernel, func(s kernel.Snapshot) bool { return checkPolicy(s, 8, false) })
		count := 0
		for _, notice := range state.Notices {
			if notice.Type == "idPolicy" {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("expected one policy adjustment notice, got %d", count)
		}
	}
}
