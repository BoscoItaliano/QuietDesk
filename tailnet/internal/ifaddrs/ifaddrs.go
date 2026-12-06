//go:build (android || linux || darwin) && cgo

// Package ifaddrs lists network interfaces through libc getifaddrs.
//
// Android 11 and later deny app processes the NETLINK_ROUTE bind and RTM_GETLINK dump that Go's
// net.Interfaces needs, so the embedded Tailscale node could not start its network monitor and every
// account line stayed in the error state. bionic's getifaddrs only needs the still permitted RTM_GETADDR.
package ifaddrs

/*
#include <sys/types.h>
#include <sys/socket.h>
#include <sys/ioctl.h>
#include <net/if.h>
#include <netinet/in.h>
#include <ifaddrs.h>
#include <string.h>
#include <unistd.h>

static int quietdesk_if_mtu(const char *name) {
	struct ifreq request;
	int fd = socket(AF_INET, SOCK_DGRAM, 0);
	int mtu = 0;
	if (fd < 0) return 0;
	memset(&request, 0, sizeof(request));
	strncpy(request.ifr_name, name, IFNAMSIZ - 1);
	if (ioctl(fd, SIOCGIFMTU, &request) == 0) mtu = request.ifr_mtu;
	close(fd);
	return mtu;
}
*/
import "C"

import (
	"errors"
	"net"
	"unsafe"

	"tailscale.com/net/netmon"
)

// Interfaces returns every interface that has at least one IP address or is known to the kernel by name.
func Interfaces() ([]netmon.Interface, error) {
	var head *C.struct_ifaddrs
	if rc, err := C.getifaddrs(&head); rc != 0 {
		if err == nil {
			err = errors.New("getifaddrs failed")
		}
		return nil, err
	}
	defer C.freeifaddrs(head)

	var order []string
	found := map[string]*netmon.Interface{}
	for entry := head; entry != nil; entry = entry.ifa_next {
		if entry.ifa_name == nil {
			continue
		}
		name := C.GoString(entry.ifa_name)
		item := found[name]
		if item == nil {
			item = &netmon.Interface{
				Interface: &net.Interface{
					Index: int(C.if_nametoindex(entry.ifa_name)),
					MTU:   int(C.quietdesk_if_mtu(entry.ifa_name)),
					Name:  name,
					Flags: flags(uint(entry.ifa_flags)),
				},
				AltAddrs: []net.Addr{},
			}
			found[name] = item
			order = append(order, name)
		}
		if entry.ifa_addr == nil {
			continue
		}
		ip := address(unsafe.Pointer(entry.ifa_addr))
		if ip == nil {
			continue
		}
		mask := net.CIDRMask(len(ip)*8, len(ip)*8)
		if entry.ifa_netmask != nil {
			if value := address(unsafe.Pointer(entry.ifa_netmask)); len(value) == len(ip) {
				if ones, bits := net.IPMask(value).Size(); ones != 0 || bits != 0 {
					mask = net.IPMask(value)
				}
			}
		}
		item.AltAddrs = append(item.AltAddrs, &net.IPNet{IP: ip, Mask: mask})
	}
	result := make([]netmon.Interface, 0, len(order))
	for _, name := range order {
		result = append(result, *found[name])
	}
	return result, nil
}

func address(pointer unsafe.Pointer) net.IP {
	switch (*C.struct_sockaddr)(pointer).sa_family {
	case C.AF_INET:
		raw := (*C.struct_sockaddr_in)(pointer)
		return net.IP(C.GoBytes(unsafe.Pointer(&raw.sin_addr), 4))
	case C.AF_INET6:
		raw := (*C.struct_sockaddr_in6)(pointer)
		return net.IP(C.GoBytes(unsafe.Pointer(&raw.sin6_addr), 16))
	}
	return nil
}

func flags(raw uint) net.Flags {
	var result net.Flags
	for _, pair := range [...]struct {
		bit  uint
		flag net.Flags
	}{
		{C.IFF_UP, net.FlagUp},
		{C.IFF_RUNNING, net.FlagRunning},
		{C.IFF_BROADCAST, net.FlagBroadcast},
		{C.IFF_LOOPBACK, net.FlagLoopback},
		{C.IFF_POINTOPOINT, net.FlagPointToPoint},
		{C.IFF_MULTICAST, net.FlagMulticast},
	} {
		if raw&pair.bit != 0 {
			result |= pair.flag
		}
	}
	return result
}
