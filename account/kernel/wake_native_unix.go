//go:build darwin || linux

package kernel

import (
	"context"
	"net"
	"syscall"

	"golang.org/x/sys/unix"
	"quietdesk/account/wire"
)

const nativeWakeSupported = true

func wakeIPv4(addrs []net.Addr) (source, broadcast net.IP) {
	for _, addr := range addrs {
		ipnet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip := ipnet.IP.To4()
		prefix, bits := ipnet.Mask.Size()
		if ip == nil || ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() || bits != 32 || prefix < 1 || prefix > 30 {
			continue
		}
		if source != nil {
			return nil, nil
		}
		source = ip
		broadcast = make(net.IP, net.IPv4len)
		for i := range broadcast {
			broadcast[i] = ip[i] | ^ipnet.Mask[i]
		}
	}
	return source, broadcast
}

func nativeWake(ctx context.Context, interfaceName string, packet []byte) wire.WakeReason {
	if interfaceName == "" {
		return wire.WakeNoInterface
	}
	iface, err := net.InterfaceByName(interfaceName)
	if err != nil || iface.Flags&(net.FlagUp|net.FlagBroadcast) != net.FlagUp|net.FlagBroadcast ||
		iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
		return wire.WakeNoInterface
	}
	addrs, err := iface.Addrs()
	if err != nil {
		return wire.WakeNoInterface
	}
	source, broadcast := wakeIPv4(addrs)
	if source == nil {
		return wire.WakeNoInterface
	}
	socket := net.ListenConfig{Control: func(_, _ string, raw syscall.RawConn) error {
		var socketErr error
		err := raw.Control(func(fd uintptr) {
			socketErr = unix.SetsockoptInt(int(fd), unix.SOL_SOCKET, unix.SO_BROADCAST, 1)
			if socketErr == nil {
				socketErr = bindWakeInterface(int(fd), iface.Index)
			}
		})
		if err != nil {
			return err
		}
		return socketErr
	}}
	conn, err := socket.ListenPacket(ctx, "udp4", net.JoinHostPort(source.String(), "0"))
	if err != nil {
		return wire.WakeSendFailed
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	if conn.SetWriteDeadline(deadline) != nil || ctx.Err() != nil {
		return wire.WakeSendFailed
	}
	if _, err := conn.WriteTo(packet, &net.UDPAddr{IP: broadcast, Port: 9}); err != nil {
		return wire.WakeSendFailed
	}
	return ""
}
