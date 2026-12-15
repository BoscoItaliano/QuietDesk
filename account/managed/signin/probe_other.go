//go:build !windows

package signin

// Probe never reports a Windows listener on other platforms.
func Probe() Status { return Status{State: "unsupported"} }
