// Package outbound limits HTTPS requests to administrator-approved destinations.
package outbound

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	timeout          = 10 * time.Second
	MaxResponseBytes = 1 << 20
)

var (
	ErrEndpoint      = errors.New("控制服务器地址必须使用 HTTPS 和允许的端口")
	ErrAddress       = errors.New("目标地址不在允许的出站范围内")
	ErrResolution    = errors.New("控制服务器域名解析失败")
	ErrResponseLimit = errors.New("提供商响应超过大小限制")
	specialAddresses = []netip.Prefix{
		netip.MustParsePrefix("100.64.0.0/10"),
		netip.MustParsePrefix("0.0.0.0/8"),
		// Translation and tunnel prefixes can embed an IPv4 destination.
		netip.MustParsePrefix("64:ff9b::/96"),
		netip.MustParsePrefix("64:ff9b:1::/48"),
		netip.MustParsePrefix("2002::/16"),
		netip.MustParsePrefix("::/96"),
	}
)

// NormalizeHTTPS canonicalizes a base URL, retaining an optional deployment path.
func NormalizeHTTPS(raw string) (string, error) {
	if len(raw) > 2048 || strings.Contains(raw, "#") {
		return "", ErrEndpoint
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Scheme != "https" || u.User != nil || u.Hostname() == "" || u.Opaque != "" ||
		u.RawQuery != "" || u.ForceQuery || strings.HasSuffix(u.Host, ":") {
		return "", ErrEndpoint
	}
	host := strings.ToLower(u.Hostname())
	bracketed := strings.HasPrefix(u.Host, "[")
	if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" && bracketed == ip.Is6() {
		host = ip.String()
	} else if bracketed || strings.ContainsAny(host, "[]:%") {
		return "", ErrEndpoint
	}
	port := u.Port()
	if port == "" {
		port = "443"
	}
	number, ok := allowedPort(port)
	if !ok {
		return "", ErrEndpoint
	}
	switch {
	case number != 443:
		u.Host = net.JoinHostPort(host, strconv.Itoa(number))
	case strings.Contains(host, ":"):
		u.Host = "[" + host + "]"
	default:
		u.Host = host
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func allowedPort(port string) (int, bool) {
	number, err := strconv.Atoi(port)
	return number, err == nil && (number == 443 || number >= 1024 && number <= 65535)
}

// ParseAllowlist accepts individual IP addresses and CIDR prefixes.
func ParseAllowlist(values []string) ([]netip.Prefix, error) {
	prefixes := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if ip, err := netip.ParseAddr(value); err == nil && ip.Zone() == "" {
			ip = ip.Unmap()
			prefixes = append(prefixes, netip.PrefixFrom(ip, ip.BitLen()))
			continue
		}
		prefix, err := netip.ParsePrefix(value)
		if err != nil {
			return nil, errors.New("出站允许名单须使用 IP 地址或 CIDR")
		}
		if prefix.Addr().Is4In6() && prefix.Bits() >= 96 {
			prefix = netip.PrefixFrom(prefix.Addr().Unmap(), prefix.Bits()-96)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

// NewClient returns an HTTPS client with address pinning and bounded response bodies.
func NewClient(allowed []netip.Prefix) *http.Client {
	return newClient(allowed, net.DefaultResolver.LookupNetIP, (&net.Dialer{}).DialContext, timeout)
}

type lookupIP func(context.Context, string, string) ([]netip.Addr, error)
type dialIP func(context.Context, string, string) (net.Conn, error)

func newClient(allowed []netip.Prefix, lookup lookupIP, dial dialIP, limit time.Duration) *http.Client {
	allowed = slices.Clone(allowed)
	transport := &http.Transport{
		DisableKeepAlives:      true,
		MaxResponseHeaderBytes: MaxResponseBytes,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			host, port, err := net.SplitHostPort(address)
			if err != nil {
				return nil, ErrEndpoint
			}
			if _, ok := allowedPort(port); !ok {
				return nil, ErrEndpoint
			}
			ctx, cancel := context.WithTimeout(ctx, limit)
			defer cancel()
			ip, err := netip.ParseAddr(host)
			addresses := []netip.Addr{ip}
			if err != nil {
				addresses, err = lookup(ctx, "ip", host)
				if err != nil || len(addresses) == 0 {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
					return nil, ErrResolution
				}
			}
			for _, address := range addresses {
				if !allowedAddress(address, allowed) {
					return nil, ErrAddress
				}
			}
			for _, ip := range addresses {
				conn, err := dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
				if err != nil {
					continue
				}
				// The connection is dedicated to this request, including the TLS handshake.
				if err := conn.SetDeadline(time.Now().Add(limit)); err != nil {
					conn.Close()
					return nil, err
				}
				return conn, nil
			}
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return nil, errors.New("无法连接控制服务器")
		},
	}
	return &http.Client{
		Transport: guardedTransport{transport},
		Timeout:   2 * limit,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func allowedAddress(ip netip.Addr, allowed []netip.Prefix) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	for _, prefix := range allowed {
		if prefix.Contains(ip) {
			return true
		}
	}
	return ip.IsGlobalUnicast() && !ip.IsPrivate() && !slices.ContainsFunc(specialAddresses, func(prefix netip.Prefix) bool {
		return prefix.Contains(ip)
	})
}

type guardedTransport struct{ base *http.Transport }

func (g guardedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || req.URL.User != nil {
		return nil, ErrEndpoint
	}
	res, err := g.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if res.ContentLength > MaxResponseBytes {
		res.Body.Close()
		return nil, ErrResponseLimit
	}
	res.Body = &boundedBody{ReadCloser: res.Body, remaining: MaxResponseBytes}
	return res, nil
}

type boundedBody struct {
	io.ReadCloser
	remaining int
}

func (b *boundedBody) Read(p []byte) (int, error) {
	if b.remaining == 0 && len(p) > 0 {
		n, err := b.ReadCloser.Read(p[:1])
		if n > 0 {
			return 0, ErrResponseLimit
		}
		return 0, err
	}
	n, err := b.ReadCloser.Read(p[:min(len(p), b.remaining)])
	b.remaining -= n
	return n, err
}
