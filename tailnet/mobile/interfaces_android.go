//go:build android

package main

// Android denies Go's netlink interface listing to apps; without this the embedded node cannot start.
import _ "quietdesk/tailnet/internal/ifaddrs"
