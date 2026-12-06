//go:build (linux || darwin) && cgo

package ifaddrs

import (
	"net"
	"net/netip"
	"testing"
)

func TestInterfacesMatchSystemView(t *testing.T) {
	got, err := Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	want, err := net.Interfaces()
	if err != nil {
		t.Skip(err)
	}
	byName := map[string]int{}
	for i, item := range got {
		if item.Interface == nil || item.AltAddrs == nil {
			t.Fatalf("%+v must carry its own address list", item)
		}
		byName[item.Name] = i
	}
	for _, expected := range want {
		addrs, _ := expected.Addrs()
		if len(addrs) == 0 {
			continue
		}
		index, ok := byName[expected.Name]
		if !ok {
			t.Fatalf("missing %s", expected.Name)
		}
		item := got[index]
		const compared = net.FlagUp | net.FlagLoopback | net.FlagPointToPoint
		if item.Index != expected.Index || item.Flags&compared != expected.Flags&compared {
			t.Fatalf("%s = index %d flags %v, want %d %v", item.Name, item.Index, item.Flags, expected.Index, expected.Flags)
		}
		have := map[netip.Prefix]bool{}
		listed, _ := item.Addrs()
		for _, addr := range listed {
			network := addr.(*net.IPNet)
			ip, _ := netip.AddrFromSlice(network.IP)
			ones, _ := network.Mask.Size()
			have[netip.PrefixFrom(ip.Unmap(), ones)] = true
		}
		for _, addr := range addrs {
			network, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip, _ := netip.AddrFromSlice(network.IP)
			ones, _ := network.Mask.Size()
			if prefix := netip.PrefixFrom(ip.Unmap(), ones); !have[prefix] {
				t.Fatalf("%s misses %v, has %v", item.Name, prefix, have)
			}
		}
	}
}
