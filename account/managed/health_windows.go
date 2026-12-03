package managed

import (
	"fmt"

	"golang.org/x/sys/windows"
)

func healthSystem(dir string) (string, uint64, uint64) {
	os := windows.RtlGetVersion()
	version := fmt.Sprintf("%d.%d.%d", os.MajorVersion, os.MinorVersion, os.BuildNumber)
	var available, total uint64
	path, err := windows.UTF16PtrFromString(dir)
	if err != nil || windows.GetDiskFreeSpaceEx(path, &available, &total, nil) != nil {
		return version, 0, 0
	}
	return version, available, total
}
