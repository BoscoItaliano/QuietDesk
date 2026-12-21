package web

import "testing"

func TestAuditPrettyDetail(t *testing.T) {
	for _, tc := range []struct{ raw, want string }{
		{`{"a":[1,"<&>"]}`, "{\n  \"a\": [\n    1,\n    \"<&>\"\n  ]\n}"},
		{"", ""}, {"  <raw>&", "  <raw>&"}, {`{"partial":`, `{"partial":`},
	} {
		if got := (auditItem{Detail: tc.raw}).PrettyDetail(); got != tc.want {
			t.Errorf("PrettyDetail(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestAccountRoute(t *testing.T) {
	for _, tc := range []struct{ route, viewer, host string }{
		{"lan", "局域网直连", "直连"},
		{"relay", "平台中继", "中继"},
		{"publicDirect", "公网直连", ""},
		{"line", "", "组网线路"},
		{"line:platform", "公共网络", ""},
		{"line:ln_abcdefghijkl", "个人线路", ""},
		{"unknown", "", ""},
	} {
		if viewer, host := accountRoute(tc.route, true), accountRoute(tc.route, false); viewer != tc.viewer || host != tc.host {
			t.Errorf("route %q: viewer %q, host %q", tc.route, viewer, host)
		}
	}
}
