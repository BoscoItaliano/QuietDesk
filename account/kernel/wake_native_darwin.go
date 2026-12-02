package kernel

import "golang.org/x/sys/unix"

func bindWakeInterface(fd, index int) error {
	return unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_BOUND_IF, index)
}
