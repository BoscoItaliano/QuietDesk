package signin

import (
	"encoding/binary"
	"net/netip"
	"strings"
	"testing"
)

func listenerRows(pid uint32, port uint16, addr string) []byte {
	buf := make([]byte, 28)
	binary.LittleEndian.PutUint32(buf, 1)
	binary.LittleEndian.PutUint32(buf[4:], 2)
	copy(buf[8:], netip.MustParseAddr(addr).AsSlice())
	binary.BigEndian.PutUint16(buf[12:], port)
	binary.LittleEndian.PutUint32(buf[24:], pid)
	return buf
}

func TestWindowsSignInNeedsTheActualServiceListener(t *testing.T) {
	ip := netip.MustParseAddr("192.168.10.3")
	table := listenerRows(30, 3390, "0.0.0.0")
	ok := func(table []byte) bool { return ownsListener(table, 30, ip, 3390) }
	if !ok(table) || !ok(listenerRows(30, 3390, ip.String())) {
		t.Fatal("owned IPv4 listener missing")
	}
	for _, t2 := range [][]byte{nil, table[:27], listenerRows(31, 3390, ip.String()), listenerRows(30, 3390, "192.168.10.8"), listenerRows(30, 3389, ip.String())} {
		if ok(t2) {
			t.Fatal("trusted a missing or unrelated socket")
		}
	}
	table = append(table, listenerRows(35, 3390, ip.String())[4:]...)
	binary.LittleEndian.PutUint32(table, 2)
	if ok(table) {
		t.Fatal("ambiguous port ownership")
	}
	binary.LittleEndian.PutUint32(table, ^uint32(0))
	if ok(table) {
		t.Fatal("invalid row count")
	}
}

func TestWindowsSignInBindsPortAdapterAndNetworkButFollowsDHCP(t *testing.T) {
	nic := adapter{"LAN", "interface-guid", "network-guid", []netip.Addr{netip.MustParseAddr("10.2.3.4")}}
	check := func(port uint16) Status {
		return listeners(port, 30, listenerRows(30, port, "0.0.0.0"), []adapter{nic})
	}
	s := check(3389)
	if len(s.Options) != 1 || s.State != "ready" {
		t.Fatalf("unexpected %#v", s)
	}
	key := s.Options[0].Binding
	if !ValidBinding(key) || s.Address(key) != "10.2.3.4:3389" || s.Address("") != "" || check(3390).Address(key) != "" {
		t.Fatal("port not bound")
	}
	nic.addresses[0] = netip.MustParseAddr("10.2.3.9")
	if check(3389).Address(key) != "10.2.3.9:3389" {
		t.Fatal("lease change")
	}
	nic.network = "other-network"
	if check(3389).Address(key) != "" {
		t.Fatal("changed network was advertised")
	}
	nic.network = "network-guid"
	nic.device = "other-adapter"
	if check(3389).Address(key) != "" {
		t.Fatal("changed interface was advertised")
	}
	nic.addresses = append(nic.addresses, netip.MustParseAddr("10.0.0.2"))
	if len(check(3389).Options) != 0 {
		t.Fatal("ambiguous addresses")
	}
	nic.addresses = []netip.Addr{netip.MustParseAddr("203.0.113.10")}
	if len(check(3389).Options) != 0 {
		t.Fatal("public address")
	}
	s.Options = append(s.Options, s.Options[0])
	if s.Address(key) != "" || ValidBinding(strings.Repeat("G", 64)) {
		t.Fatal("malformed binding")
	}
}
