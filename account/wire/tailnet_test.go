package wire

import (
	"errors"
	"testing"
)

func TestTailnetControlURLAllowsADeploymentPath(t *testing.T) {
	const base = "https://control.example:8443/headscale"
	if !ValidTailnetControlURL(base, false) || ValidServerURL(base, false) {
		t.Fatal("personal Headscale must accept a base path without relaxing account origins")
	}
	if !ValidTailnetControlURL("https://[2001:db8::1]/headscale", false) ||
		!ValidTailnetControlURL("http://127.0.0.1:8443/headscale", true) {
		t.Fatal("valid IPv6 and test loopback endpoints were rejected")
	}
	for _, unsafe := range []string{"https://admin@control.example/headscale", "https://control.example/headscale?",
		"https://control.example/headscale#", "https://control.example:80/headscale", "http://control.example/headscale",
		"https://control.example/head scale",
	} {
		if ValidTailnetControlURL(unsafe, true) {
			t.Fatalf("accepted unsafe control endpoint %q", unsafe)
		}
	}
}

func TestTailnetAuthURLBindsSchemeHostAndPort(t *testing.T) {
	const base = "https://control.example:8443/headscale"
	const relative = "/register?ticket=placeholder#complete"
	valid := "https://CONTROL.example:8443" + relative
	if got, err := ValidTailnetAuthURL("  "+valid+"  ", base); err != nil || got != valid {
		t.Fatal("the approved origin's path, query, and fragment were not preserved")
	}
	for _, other := range []string{"http://control.example:8443", "https://control.example", "https://control.example:8444",
		"https://control.example.evil.invalid:8443", "https://account@control.example:8443",
		"https://control.example:8443\\@evil.invalid",
	} {
		if got, err := ValidTailnetAuthURL(other+relative, base); got != "" || !errors.Is(err, ErrInvalidTailnetAuthURL) {
			t.Fatalf("accepted foreign login origin %q", other)
		}
	}
}

func TestOfficialTailnetAuthURLAllowsOnlyLoginHosts(t *testing.T) {
	for _, expected := range []string{"https://login.tailscale.com/register", "https://controlplane.tailscale.com:443/register"} {
		if got, err := ValidTailnetAuthURL(expected, ""); err != nil || got != expected {
			t.Fatalf("official login URL was rejected: %v", err)
		}
	}
	for _, unsafe := range []string{"https://api.tailscale.com/register", "https://login.tailscale.com.evil.invalid/register",
		"https://login.tailscale.com:8443/register", "http://login.tailscale.com/register",
	} {
		if got, err := ValidTailnetAuthURL(unsafe, ""); got != "" || !errors.Is(err, ErrInvalidTailnetAuthURL) {
			t.Fatalf("accepted foreign official login endpoint %q", unsafe)
		}
	}
}
