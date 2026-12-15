// Package signin describes a local Windows Remote Desktop listener. It never
// changes Windows configuration or receives Windows sign-in credentials.
package signin

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"net/netip"
	"sort"
	"strings"

	"quietdesk/account/wire"
)

type Status struct {
	State   string   `json:"state"`
	Options []Option `json:"options,omitempty"`
}

// Binding is local to this PC, adapter, network and listener port. DHCP may
// change the address on that network. A different adapter needs fresh consent.
type Option struct {
	Binding   string `json:"binding"`
	Interface string `json:"interface"`
	Address   string `json:"address"`
}

func ValidBinding(s string) bool {
	if len(s) != 64 || strings.ToLower(s) != s {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}

func (s Status) Address(binding string) string {
	if s.State != "ready" || !ValidBinding(binding) {
		return ""
	}
	var result string
	for _, opt := range s.Options {
		if opt.Binding == binding {
			if result != "" || !wire.ValidWindowsSignInAddress(opt.Address) {
				return ""
			}
			result = opt.Address
		}
	}
	return result
}

type adapter struct {
	name, device, network string
	addresses             []netip.Addr
}

// GetExtendedTcpTable with TCP_TABLE_OWNER_PID_LISTENER returns a DWORD
// count followed by MIB_TCPROW_OWNER_PID rows. Address and port are in network
// byte order. Reject partial snapshots and sockets owned by other services.
func ownsListener(table []byte, pid uint32, ip netip.Addr, port uint16) bool {
	const size = 24
	if len(table) < 4 || pid == 0 || !ip.Is4() || port == 0 {
		return false
	}
	n := binary.LittleEndian.Uint32(table)
	if uint64(n)*size > uint64(len(table)-4) {
		return false
	}
	found := false
	for i := 0; i < int(n); i++ {
		row := table[4+i*size:][:size]
		if binary.LittleEndian.Uint32(row) != 2 || binary.BigEndian.Uint16(row[8:]) != port {
			continue
		}
		addr := netip.AddrFrom4([4]byte(row[4:8]))
		if !addr.IsUnspecified() && addr != ip {
			continue
		}
		if binary.LittleEndian.Uint32(row[20:]) != pid {
			return false
		}
		found = true
	}
	return found
}

func listeners(port uint16, pid uint32, table []byte, adapters []adapter) Status {
	state := Status{State: "network"}
	for _, nic := range adapters {
		if nic.device == "" || nic.network == "" {
			continue
		}
		var addrs []netip.AddrPort
		for _, ip := range nic.addresses {
			ap := netip.AddrPortFrom(ip, port)
			if !wire.ValidWindowsSignInAddress(ap.String()) {
				continue
			}
			if state.State == "network" {
				state.State = "listener"
			}
			if ownsListener(table, pid, ip, port) {
				addrs = append(addrs, ap)
			}
		}
		// Avoid silently choosing between several addresses on one interface.
		if len(addrs) != 1 {
			continue
		}
		key := sha256.Sum256(binary.BigEndian.AppendUint16([]byte(nic.device+"\x00"+nic.network+"\x00"), port))
		state.Options = append(state.Options, Option{Binding: hex.EncodeToString(key[:]), Interface: nic.name, Address: addrs[0].String()})
	}
	sort.Slice(state.Options, func(i, j int) bool { return state.Options[i].Binding < state.Options[j].Binding })
	if len(state.Options) > 0 {
		state.State = "ready"
	}
	return state
}
