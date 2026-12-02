package kernel

import (
	"context"
	"encoding/json"
	"net"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
	"quietdesk/account/wire"
)

const nativeWakeSupported = true

type windowsWakeBinding struct {
	Name      string
	Interface windows.GUID
	Network   windows.GUID
	Source    [4]byte
	Broadcast [4]byte
}

func WindowsWakeBinding(name string) (string, error) {
	binding, _, err := windowsWakeInterface(name)
	if err != nil {
		return "", err
	}
	data, err := json.Marshal(binding)
	return string(data), err
}

func windowsWakeInterface(name string) (windowsWakeBinding, int, error) {
	iface, err := net.InterfaceByName(name)
	if err != nil || iface.Flags&(net.FlagUp|net.FlagBroadcast) != net.FlagUp|net.FlagBroadcast ||
		iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
		return windowsWakeBinding{}, 0, noWindowsWakeInterface()
	}
	row := windows.MibIfRow2{InterfaceIndex: uint32(iface.Index)}
	if err := windows.GetIfEntry2Ex(windows.MibIfEntryNormalWithoutStatistics, &row); err != nil ||
		row.OperStatus != windows.IfOperStatusUp || row.InterfaceGuid == (windows.GUID{}) || row.NetworkGuid == (windows.GUID{}) ||
		(row.Type != windows.IF_TYPE_ETHERNET_CSMACD && row.Type != windows.IF_TYPE_IEEE80211) {
		return windowsWakeBinding{}, 0, noWindowsWakeInterface()
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return windowsWakeBinding{}, 0, noWindowsWakeInterface()
	}
	source, broadcast := wakeIPv4(addrs)
	if source == nil {
		return windowsWakeBinding{}, 0, noWindowsWakeInterface()
	}
	return windowsWakeBinding{iface.Name, row.InterfaceGuid, row.NetworkGuid, [4]byte(source), [4]byte(broadcast)}, iface.Index, nil
}

func noWindowsWakeInterface() error {
	return Error{Code: "no_interface", Message: "需要已连接且网络身份可确认的单 IPv4 广播接口"}
}

func nativeWake(ctx context.Context, configured string, packet []byte) wire.WakeReason {
	var enrolled windowsWakeBinding
	if json.Unmarshal([]byte(configured), &enrolled) != nil {
		return wire.WakeNoInterface
	}
	current, index, err := windowsWakeInterface(enrolled.Name)
	if err != nil || current != enrolled {
		return wire.WakeNoInterface
	}
	socket := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var socketErr error
		err := raw.Control(func(fd uintptr) {
			socketErr = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_BROADCAST, 1)
		})
		if err != nil {
			return err
		}
		return socketErr
	}}
	conn, err := socket.ListenPacket(ctx, "udp4", net.JoinHostPort(net.IP(current.Source[:]).String(), "0"))
	if err != nil {
		return wire.WakeSendFailed
	}
	defer conn.Close()
	raw, err := conn.(*net.UDPConn).SyscallConn()
	if err != nil {
		return wire.WakeSendFailed
	}
	address := syscall.RawSockaddrInet4{Family: windows.AF_INET, Addr: current.Broadcast}
	// Winsock encodes the destination port in network order.
	*(*[2]byte)(unsafe.Pointer(&address.Port)) = [2]byte{0, 9}
	control := struct {
		Header windows.WSACMSGHDR
		Info   windows.IN_PKTINFO
	}{
		Header: windows.WSACMSGHDR{Len: unsafe.Sizeof(windows.WSACMSGHDR{}) + unsafe.Sizeof(windows.IN_PKTINFO{}),
			Level: windows.IPPROTO_IP, Type: windows.IP_PKTINFO},
		Info: windows.IN_PKTINFO{Addr: current.Source, Ifindex: uint32(index)},
	}
	buffer := windows.WSABuf{Len: uint32(len(packet)), Buf: &packet[0]}
	msg := windows.WSAMsg{
		Name: (*syscall.RawSockaddrAny)(unsafe.Pointer(&address)), Namelen: int32(unsafe.Sizeof(address)),
		Buffers: &buffer, BufferCount: 1,
		Control: windows.WSABuf{Len: uint32(unsafe.Sizeof(control)), Buf: (*byte)(unsafe.Pointer(&control))},
	}
	latest, latestIndex, err := windowsWakeInterface(enrolled.Name)
	if err != nil || latest != current || latestIndex != index {
		return wire.WakeNoInterface
	}
	var sent uint32
	var sendErr error
	err = raw.Write(func(fd uintptr) bool {
		if sendErr = ctx.Err(); sendErr == nil {
			sendErr = windows.WSASendMsg(windows.Handle(fd), &msg, 0, &sent, nil, nil)
		}
		return true
	})
	if err != nil || sendErr != nil || sent != uint32(len(packet)) {
		return wire.WakeSendFailed
	}
	return ""
}
