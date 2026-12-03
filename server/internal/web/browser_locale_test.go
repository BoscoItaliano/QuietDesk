package web

import (
	"bytes"
	"net/http/httptest"
	"strings"
	"testing"

	"quietdesk/server/internal/browserhost"
)

func TestBrowserDirectoryLocaleAndDeviceName(t *testing.T) {
	request := httptest.NewRequest("GET", "/me/browser?lang=system", nil)
	request.Header.Set("Accept-Language", "fr, zh-CN;q=0.4, en-US;q=0.8")
	locale := selectBrowserLocale(request)
	if locale.Tag != "en" {
		t.Fatalf("system locale = %q", locale.Tag)
	}
	data := struct {
		Locale  browserLocale
		Token   string
		Targets []browserhost.Target
	}{
		Locale:  locale,
		Targets: []browserhost.Target{{Name: "研发 <desk>", Issued: true}},
	}
	var output bytes.Buffer
	if err := templates.ExecuteTemplate(&output, "browser", Page{Data: data}); err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`lang="en"`, `method="post" action="/me/browser?lang=system"`, "研发 &lt;desk&gt;", "Revoke browser session"} {
		if !strings.Contains(output.String(), expected) {
			t.Fatalf("browser directory omitted %q", expected)
		}
	}
	request = httptest.NewRequest("GET", "/me/browser?lang=zh-CN", nil)
	request.Header.Set("Accept-Language", "en")
	if locale = selectBrowserLocale(request); locale.Tag != "zh-CN" {
		t.Fatalf("explicit locale = %q", locale.Tag)
	}
}
