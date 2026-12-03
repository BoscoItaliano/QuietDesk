package managed

import "golang.org/x/sys/unix"

func healthSystem(dir string) (string, uint64, uint64) {
	version, _ := unix.Sysctl("kern.osproductversion")
	var fs unix.Statfs_t
	if err := unix.Statfs(dir, &fs); err != nil {
		return version, 0, 0
	}
	return version, fs.Bavail, fs.Blocks
}
