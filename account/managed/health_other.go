//go:build !darwin && !windows

package managed

func healthSystem(string) (string, uint64, uint64) {
	return "", 0, 0
}
