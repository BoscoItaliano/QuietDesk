package kernel

import "net"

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
