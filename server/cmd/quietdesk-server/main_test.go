package main

import (
	"io"
	"testing"
)

func TestProxyCannotBindPublicListener(t *testing.T) {
	args := []string{"--master-key-file", "unused", "--behind-proxy", "--listen", "198.51.100.3:8443"}
	if _, err := parseOptions("serve", args, io.Discard); err == nil {
		t.Fatal("accepted public HTTP proxy listener")
	}
	args[len(args)-1] = "[::1]:8443"
	if _, err := parseOptions("serve", args, io.Discard); err != nil {
		t.Fatalf("rejected IPv6 loopback listener: %v", err)
	}
}
