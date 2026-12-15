// QuietDesk's private JSON-lines backend for its embedded Tailscale node.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"

	"quietdesk/account/managed/signin"
	"quietdesk/tailnet/internal/browserhost"
	"quietdesk/tailnet/internal/node"

	"tailscale.com/tsnet"
	"tailscale.com/types/logger"
	"tailscale.com/util/dnsname"
)

type request = node.Request
type response = node.Response
type peerRoute = node.PeerRoute
type outboundRoute = node.OutboundRoute
type helper = node.Helper

var (
	normalizedControlURL = node.NormalizedControlURL
	nodeStateDir         = node.NodeStateDir
	enrolledNodeState    = node.EnrolledNodeState
	persistedListenPort  = node.PersistedListenPort
	writeListenPort      = node.WriteListenPort
	readListenPort       = node.ReadListenPort
	outboundPeerRoutes   = node.OutboundPeerRoutes
	serve                = node.Serve
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--windows-sign-in-status" {
		if err := json.NewEncoder(os.Stdout).Encode(signin.Probe()); err != nil {
			os.Exit(2)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "--browser-host" {
		if err := browserhost.Run(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return
	}
	if len(os.Args) == 3 && os.Args[1] == "--browser-controller" {
		if err := browserhost.ServeController(os.Args[2]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "--account" {
		if err := runAccount(os.Args[2:], os.Stdin, os.Stdout, os.Stderr); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return
	}
	stateDir := flag.String("state-dir", "", "private node state directory")
	controlURL := flag.String("control-url", "", "custom HTTPS control server URL")
	listenPort := flag.Uint("listen-port", 0, "WireGuard UDP port (0 reuses a port in the state directory)")
	flag.Parse()
	if *stateDir == "" || flag.NArg() != 0 || *listenPort > 65535 {
		os.Exit(2)
	}
	control, err := normalizedControlURL(*controlURL)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	log.SetOutput(io.Discard)
	// Enrollment uses the identity and login explicitly selected inside QuietDesk.
	clearTailnetEnvironment(false)
	machine, _ := os.Hostname()
	nodeDir, enrollmentURL := enrolledNodeState(*stateDir, control)
	srv := tsnet.Server{Dir: nodeDir, Hostname: dnsname.SanitizeHostname("quietdesk-" + machine),
		Logf: logger.Discard, UserLogf: logger.Discard, ControlURL: enrollmentURL, Port: uint16(*listenPort)}
	h := helper{Server: &srv, PortStateDir: nodeDir}
	defer srv.Close()
	defer h.CloseRoutes()
	serve(os.Stdin, os.Stdout, h.Handle)
}
