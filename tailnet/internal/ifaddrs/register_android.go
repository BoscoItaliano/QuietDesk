//go:build android && cgo

package ifaddrs

import (
	"net"

	"tailscale.com/net/netmon"
)

func init() {
	netmon.RegisterInterfaceGetter(func() ([]netmon.Interface, error) {
		// Older Android versions and privileged installs still allow the complete netlink view.
		if all, err := net.Interfaces(); err == nil {
			result := make([]netmon.Interface, len(all))
			for i := range all {
				result[i].Interface = &all[i]
			}
			return result, nil
		}
		return Interfaces()
	})
}
