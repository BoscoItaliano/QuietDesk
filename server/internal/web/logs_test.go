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
