package kernel

import "golang.org/x/sys/unix"

func bindWakeInterface(fd, index int) error {
	return unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_BINDTOIFINDEX, index)
}
