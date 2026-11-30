package wire

import (
	"errors"
	"net/url"
	"strings"
)

var ErrInvalidTailnetAuthURL = errors.New("Tailscale 返回的网页登录地址不属于当前控制服务器")

// ValidTailnetControlURL checks a configured Headscale URL, including an optional deployment path.
func ValidTailnetControlURL(raw string, allowLoopbackHTTP bool) bool {
	if len(raw) > 2048 {
		return false
	}
	parsed, err := url.Parse(raw)
	if err != nil || !validHTTPSEndpoint(parsed, raw, allowLoopbackHTTP, true) {
		return false
	}
	_, afterScheme, _ := strings.Cut(raw, "://")
	_, path, _ := strings.Cut(afterScheme, "/")
	return !strings.ContainsFunc(path, func(c rune) bool {
		alphanumeric := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
		return !alphanumeric && !strings.ContainsRune("/-._~!$&'()*+,;=:@%", c)
	})
}

// ValidTailnetAuthURL checks an offered browser login URL against the control origin.
// An empty control URL selects the official Tailscale login hosts.
func ValidTailnetAuthURL(raw, normalizedControlURL string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	for i := 0; i < len(raw); i++ {
		b := raw[i]
		if b <= 0x20 || b >= 0x7F || b == '\\' {
			return "", ErrInvalidTailnetAuthURL
		}
	}
	withoutFragment, _, _ := strings.Cut(raw, "#")
	auth, err := url.Parse(withoutFragment)
	if err != nil || auth.Hostname() == "" || auth.User != nil || (auth.Scheme != "https" && auth.Scheme != "http") {
		return "", ErrInvalidTailnetAuthURL
	}
	authHost, authPort := strings.ToLower(auth.Hostname()), tailnetPort(auth)
	if normalizedControlURL == "" {
		if auth.Scheme == "https" && authPort == "443" &&
			(authHost == "login.tailscale.com" || authHost == "controlplane.tailscale.com") {
			return raw, nil
		}
		return "", ErrInvalidTailnetAuthURL
	}
	control, err := url.Parse(normalizedControlURL)
	if err != nil || control.Hostname() == "" || control.User != nil ||
		auth.Scheme != control.Scheme || authHost != strings.ToLower(control.Hostname()) || authPort != tailnetPort(control) {
		return "", ErrInvalidTailnetAuthURL
	}
	return raw, nil
}

func tailnetPort(endpoint *url.URL) string {
	if port := endpoint.Port(); port != "" {
		return port
	}
	if endpoint.Scheme == "https" {
		return "443"
	}
	return "80"
}
