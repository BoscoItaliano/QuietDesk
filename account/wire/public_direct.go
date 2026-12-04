package wire

import "net/netip"

type PublicDirectEndpoint struct {
	IP   string `json:"ip"`
	Port int    `json:"port"`
}

var reservedPublicDirectPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
}

func (p PublicDirectEndpoint) Canonical() (PublicDirectEndpoint, bool) {
	ip, err := netip.ParseAddr(p.IP)
	if err != nil || ip.Zone() != "" || ip.Is4In6() || !ip.IsGlobalUnicast() || ip.IsPrivate() ||
		p.Port < 1 || p.Port > 65535 || ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return PublicDirectEndpoint{}, false
	}
	for _, prefix := range reservedPublicDirectPrefixes {
		if prefix.Contains(ip) {
			return PublicDirectEndpoint{}, false
		}
	}
	return PublicDirectEndpoint{IP: ip.String(), Port: p.Port}, true
}
